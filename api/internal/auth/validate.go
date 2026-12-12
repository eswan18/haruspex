package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// The errors a token check can end in. Use errors.Is. Their text never
// contains the token.
var (
	// ErrNoToken: the request carries no usable "Authorization: Bearer"
	// credential.
	ErrNoToken = errors.New("no bearer token")
	// ErrInvalidToken: a verdict on the token. Bad signature, wrong
	// algorithm, issuer, audience or type, expired, missing claims, or no
	// key for its kid.
	ErrInvalidToken = errors.New("token not accepted")
	// ErrKeysUnreachable: identity's keys could not be fetched, so no
	// verdict was reached. A bearer caller is told 503 with Retry-After,
	// never 401 (which would make an agent restart a sign-in that cannot
	// succeed).
	ErrKeysUnreachable = errors.New("identity's keys are unreachable")
	// ErrInsufficientScope: the token is good but lacks a needed scope.
	ErrInsufficientScope = errors.New("insufficient scope")
	// ErrNotConfigured: bearer tokens are not accepted here because
	// MCP_RESOURCE_URL or IDP_PUBLIC_URL is unset.
	ErrNotConfigured = errors.New("bearer authentication is not configured")
	// ErrAudienceNotConfigured: IDP_AUDIENCE is unset, so no session token
	// can be accepted. See ValidateSession.
	ErrAudienceNotConfigured = errors.New("IDP_AUDIENCE is not set; session tokens are refused")
	// ErrUnknownUser: the token's subject has no haruspex account. Accounts
	// are created only by the browser sign-in.
	ErrUnknownUser = errors.New("no haruspex account for this subject")
	// ErrDeactivated: the account is switched off.
	ErrDeactivated = errors.New("account is deactivated")
)

// SessionClaims is what a validated session token says about its holder.
type SessionClaims struct {
	// Subject is identity's user id, users.idp_user_id.
	Subject string
	// Username and Email are nil when the claim is absent or not a string.
	// The old code read them with unchecked casts; the callback's
	// create-or-sync depends on telling "absent" from "empty".
	Username *string
	Email    *string
	// ExpiresAt is the exp claim.
	ExpiresAt time.Time
}

// BearerClaims is what a validated bearer token says.
type BearerClaims struct {
	Subject  string
	ClientID string
	// Scopes is the scope claim split on whitespace; empty when the claim
	// is absent or not a string.
	Scopes    []string
	ExpiresAt time.Time
}

// HasScope reports whether the token was granted scope.
func (c BearerClaims) HasScope(scope string) bool { return slices.Contains(c.Scopes, scope) }

// ValidatorConfig is what token validation needs to know. The comments name
// the environment variable each value comes from.
type ValidatorConfig struct {
	// IDPBaseURL (IDP_BASE_URL) is where the keys are fetched from.
	IDPBaseURL string
	// Issuer (IDP_PUBLIC_URL) is the exact expected iss. A trailing slash
	// matters. Never IDPBaseURL: tokens name the public address.
	Issuer string
	// SessionAudience (IDP_AUDIENCE, trimmed) must be in a session token's
	// aud. Empty refuses every session token.
	SessionAudience string
	// BearerResource (MCP_RESOURCE_URL, trimmed) must be in a bearer
	// token's aud, and must NOT be in a session token's.
	BearerResource string
	// HTTPClient fetches the keys. Nil means a client with idpClientTimeout.
	// Either way the validator's copy never follows a redirect.
	HTTPClient *http.Client
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
}

// Validator checks identity's access tokens. One per process: it owns the
// key cache, which the session path and the bearer path share.
type Validator struct {
	keys            *keySet
	issuer          string
	sessionAudience string
	bearerIssuer    string
	bearerResource  string
	now             func() time.Time
}

// NewValidator builds a Validator. It makes no network call; keys are
// fetched when the first token arrives.
func NewValidator(c ValidatorConfig) *Validator {
	now := c.Now
	if now == nil {
		now = time.Now
	}
	return &Validator{
		keys:            newKeySet(c.IDPBaseURL, refuseRedirects(c.HTTPClient), now),
		issuer:          c.Issuer,
		sessionAudience: strings.TrimSpace(c.SessionAudience),
		// The MCP gate trimmed both of its values (lib/mcp/config.ts); the
		// session path compared the issuer untrimmed.
		bearerIssuer:   strings.TrimSpace(c.Issuer),
		bearerResource: strings.TrimSpace(c.BearerResource),
		now:            now,
	}
}

// BearerConfigured reports whether bearer tokens can be accepted at all.
func (v *Validator) BearerConfigured() bool {
	return v.bearerResource != "" && v.bearerIssuer != ""
}

// verified is a token whose signature checked out, before any claim has.
type verified struct {
	typ    any // the typ header as decoded, nil when absent
	claims map[string]json.RawMessage
}

// verify parses a compact JWS, accepts ES256 and nothing else, and checks the
// signature against identity's key for the token's kid.
//
// The algorithm allow-list is applied by the parser, before any key is
// looked at, so "none" and the HS256-with-the-public-key trick are refused
// without the key set being consulted.
func (v *Validator) verify(ctx context.Context, token string) (verified, error) {
	jws, err := jose.ParseSignedCompact(token, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		// The parser's message is not passed on: it describes the token.
		return verified{}, invalid("not a compact JWS signed with ES256")
	}
	if len(jws.Signatures) != 1 {
		return verified{}, invalid("not exactly one signature")
	}
	header := jws.Signatures[0].Protected
	key, err := v.keys.key(ctx, header.KeyID)
	switch {
	case errors.Is(err, ErrKeysUnreachable):
		return verified{}, err
	case err != nil:
		return verified{}, invalid(err.Error())
	}
	payload, err := jws.Verify(key)
	if err != nil {
		return verified{}, invalid("signature verification failed")
	}
	var claims map[string]json.RawMessage
	if err := json.Unmarshal(payload, &claims); err != nil || claims == nil {
		return verified{}, invalid("payload is not a JSON object")
	}
	return verified{typ: header.ExtraHeaders[jose.HeaderType], claims: claims}, nil
}

func invalid(reason string) error { return fmt.Errorf("%w: %s", ErrInvalidToken, reason) }

// ValidateSession validates the access token held in the "token" cookie, as
// validateIDPToken did (platform.md section 2.6), and returns its claims.
//
// Checked: ES256 signature by one of identity's keys; iss equal to
// IDP_PUBLIC_URL exactly; exp in the future with no tolerance; nbf, when
// present, not in the future; aud contains IDP_AUDIENCE; aud does not
// contain MCP_RESOURCE_URL (an MCP token, possibly read-only and held by a
// third party, must not become a browser session); sub present.
//
// Not checked, as before: the typ header, scope, email_verified, revocation.
//
// Stricter than the old code in three ways. The algorithm is pinned to
// ES256 (it was whatever the key allowed). exp is required (a token without
// one never expired). And an unset IDP_AUDIENCE refuses every token with
// ErrAudienceNotConfigured, where the old code skipped the audience check:
// identity signs every app's tokens with one key, so "unchecked" let any
// other app's token act as a haruspex session.
//
// Errors: ErrInvalidToken, ErrKeysUnreachable, ErrAudienceNotConfigured.
func (v *Validator) ValidateSession(ctx context.Context, token string) (SessionClaims, error) {
	if v.sessionAudience == "" {
		return SessionClaims{}, ErrAudienceNotConfigured
	}
	tok, err := v.verify(ctx, token)
	if err != nil {
		return SessionClaims{}, err
	}
	exp, err := v.checkStandardClaims(tok.claims, v.issuer, true)
	if err != nil {
		return SessionClaims{}, err
	}
	sub := stringClaim(tok.claims, "sub")
	audiences := audienceClaim(tok.claims)

	if !slices.Contains(audiences, v.sessionAudience) {
		slog.WarnContext(ctx, "Refused a token minted for another audience", "sub", deref(sub), "aud", audiences)
		return SessionClaims{}, invalid("audience is not this app")
	}
	if v.bearerResource != "" && slices.Contains(audiences, v.bearerResource) {
		slog.WarnContext(ctx, "Refused an MCP access token as a web session token", "sub", deref(sub))
		return SessionClaims{}, invalid("MCP access tokens are not valid web session tokens")
	}
	if sub == nil || *sub == "" {
		return SessionClaims{}, invalid("sub is missing")
	}
	return SessionClaims{
		Subject:   *sub,
		Username:  stringClaim(tok.claims, "username"),
		Email:     stringClaim(tok.claims, "email"),
		ExpiresAt: exp,
	}, nil
}

// ValidateBearer validates an "Authorization: Bearer" access token for
// /api/v1 and /mcp, as verifyAccessToken did (integrations.md section 2.3):
// ES256; header typ "at+jwt" (any case, with or without "application/");
// iss equal to IDP_PUBLIC_URL; aud containing MCP_RESOURCE_URL exactly; exp,
// iat, sub and client_id present; exp in the future with no tolerance.
//
// A session token fails here twice over: its typ may pass, but its audience
// is the web client's, not the MCP resource.
//
// Errors: ErrNotConfigured, ErrInvalidToken, ErrKeysUnreachable. An unknown
// kid is ErrInvalidToken, not ErrKeysUnreachable.
func (v *Validator) ValidateBearer(ctx context.Context, token string) (BearerClaims, error) {
	if !v.BearerConfigured() {
		return BearerClaims{}, ErrNotConfigured
	}
	tok, err := v.verify(ctx, token)
	if err != nil {
		return BearerClaims{}, err
	}
	typ, ok := tok.typ.(string)
	if !ok || normalizeTyp(typ) != "application/at+jwt" {
		return BearerClaims{}, invalid(`typ is not "at+jwt"`)
	}
	for _, name := range []string{"exp", "iat", "sub", "client_id"} {
		if _, present := tok.claims[name]; !present {
			return BearerClaims{}, invalid(name + " is missing")
		}
	}
	exp, err := v.checkStandardClaims(tok.claims, v.bearerIssuer, true)
	if err != nil {
		return BearerClaims{}, err
	}
	if !slices.Contains(audienceClaim(tok.claims), v.bearerResource) {
		return BearerClaims{}, invalid("audience is not this resource")
	}
	sub := stringClaim(tok.claims, "sub")
	if sub == nil || *sub == "" {
		return BearerClaims{}, invalid("sub is missing")
	}
	clientID := stringClaim(tok.claims, "client_id")
	if clientID == nil || *clientID == "" {
		return BearerClaims{}, invalid("client_id is missing")
	}
	var scopes []string
	if scope := stringClaim(tok.claims, "scope"); scope != nil {
		scopes = strings.Fields(*scope)
	}
	return BearerClaims{Subject: *sub, ClientID: *clientID, Scopes: scopes, ExpiresAt: exp}, nil
}

// normalizeTyp is jose's comparison: case-insensitive, and a value without a
// slash is taken as an application/ subtype.
func normalizeTyp(typ string) string {
	typ = strings.ToLower(typ)
	if strings.Contains(typ, "/") {
		return typ
	}
	return "application/" + typ
}

// checkStandardClaims applies jose's rules for iss, exp, nbf and iat with
// zero clock tolerance: a token is expired when exp <= now (whole seconds)
// and not yet valid when nbf > now.
func (v *Validator) checkStandardClaims(claims map[string]json.RawMessage, issuer string, requireExp bool) (time.Time, error) {
	iss := stringClaim(claims, "iss")
	if iss == nil || *iss != issuer {
		return time.Time{}, invalid("issuer is not identity")
	}
	now := float64(v.now().Unix())

	var expiresAt time.Time
	if raw, present := claims["exp"]; present {
		exp, ok := numberClaim(raw)
		if !ok {
			return time.Time{}, invalid("exp is not a number")
		}
		if exp <= now {
			return time.Time{}, invalid("token is expired")
		}
		expiresAt = time.Unix(int64(exp), 0)
	} else if requireExp {
		return time.Time{}, invalid("exp is missing")
	}
	if raw, present := claims["nbf"]; present {
		nbf, ok := numberClaim(raw)
		if !ok {
			return time.Time{}, invalid("nbf is not a number")
		}
		if nbf > now {
			return time.Time{}, invalid("token is not yet valid")
		}
	}
	if raw, present := claims["iat"]; present {
		if _, ok := numberClaim(raw); !ok {
			return time.Time{}, invalid("iat is not a number")
		}
	}
	return expiresAt, nil
}

func numberClaim(raw json.RawMessage) (float64, bool) {
	var n float64
	if len(raw) == 0 || raw[0] == '"' || string(raw) == "null" {
		return 0, false
	}
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	return n, true
}

// stringClaim returns the claim when it is a JSON string, else nil.
func stringClaim(claims map[string]json.RawMessage, name string) *string {
	raw, ok := claims[name]
	if !ok || len(raw) == 0 || raw[0] != '"' {
		return nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil
	}
	return &s
}

// audienceClaim normalises aud to a list: a string is one audience, an array
// contributes its string members, anything else (or absent) is none.
func audienceClaim(claims map[string]json.RawMessage) []string {
	raw, ok := claims["aud"]
	if !ok {
		return nil
	}
	if s := stringClaim(claims, "aud"); s != nil {
		return []string{*s}
	}
	var members []json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil
	}
	var out []string
	for _, m := range members {
		var s string
		if len(m) > 0 && m[0] == '"' && json.Unmarshal(m, &s) == nil {
			out = append(out, s)
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
