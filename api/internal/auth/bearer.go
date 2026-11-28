package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// Wording of the bearer refusals. They come from the MCP gate
// (lib/mcp/auth.ts) and API.md section 1.3 and are shown to people.
const (
	msgSignInRequired     = "Sign in required"
	msgTokenNotAccepted   = "Token not accepted"
	msgNeedsAScope        = "This needs " + ops.ScopeRead + " or " + ops.ScopeWrite
	msgInsufficientScope  = "Insufficient scope"
	msgAccountDeactivated = "This haruspex account is deactivated."
	msgIdentityDown       = "The sign-in service (identity) is unreachable. Retry shortly."
	msgNotConfigured      = "MCP is not configured here"
	msgBrowserSessionOnly = "This needs a browser session"
)

// retryAfterSeconds is sent with the 503 for unreachable keys.
const retryAfterSeconds = "30"

// bothScopes is the scope list advertised to a client with no usable token.
const bothScopes = ops.ScopeRead + " " + ops.ScopeWrite

// BearerError is a refusal of a bearer-token request, complete enough for
// either front door to answer with: /api/v1 wraps Message in the usual error
// envelope, /mcp uses OAuthError and Message in its own body. Both send the
// headers from WriteHeaders unchanged.
//
// errors.Is(err, ErrNoToken) and friends work on it.
type BearerError struct {
	// Kind is one of ErrNoToken, ErrInvalidToken, ErrKeysUnreachable,
	// ErrInsufficientScope, ErrNotConfigured, ErrUnknownUser,
	// ErrDeactivated.
	Kind error
	// Status is the HTTP status: 401, 403 or 503.
	Status int
	// Message is the text for the client.
	Message string
	// OAuthError is the RFC 6750 error code the MCP gate put in its body:
	// "invalid_token", "insufficient_scope", "access_denied",
	// "temporarily_unavailable", "unavailable", or "" for a request with no
	// token (which has no error code by design).
	OAuthError string
	// Challenge is the WWW-Authenticate value, "" when none is sent.
	Challenge string
	// RetryAfter is the Retry-After value, "" when none is sent.
	RetryAfter string
	// reason is for the log. It never contains the token.
	reason string
}

// Error describes the refusal for a log line.
func (e *BearerError) Error() string {
	if e.reason != "" {
		return e.Kind.Error() + ": " + e.reason
	}
	return e.Kind.Error()
}

// Unwrap exposes the kind to errors.Is.
func (e *BearerError) Unwrap() error { return e.Kind }

// WriteHeaders sets WWW-Authenticate and Retry-After as the refusal
// requires. Call it before writing the status.
func (e *BearerError) WriteHeaders(w http.ResponseWriter) {
	if e.Challenge != "" {
		w.Header().Set("WWW-Authenticate", e.Challenge)
	}
	if e.RetryAfter != "" {
		w.Header().Set("Retry-After", e.RetryAfter)
	}
}

// HasAuthorization reports whether the request carries an Authorization
// header at all, even an empty or malformed one.
//
// It is the single test for "this is a bearer request": such a request has
// its cookies ignored entirely, and in exchange is exempt from the
// same-origin half of the cross-site check (pass this function as
// httpx.CrossSite.Exempt). The two must be the same test. If the exemption
// were ever wider than the cookie-ignoring, a forged cross-site request
// could ride on cookies.
func HasAuthorization(r *http.Request) bool {
	return len(r.Header.Values("Authorization")) > 0
}

// bearerPattern is the MCP gate's: scheme in any case, one token, nothing
// after it but white space.
var bearerPattern = regexp.MustCompile(`(?i)^Bearer\s+(\S+)\s*$`)

func bearerToken(r *http.Request) (string, bool) {
	m := bearerPattern.FindStringSubmatch(r.Header.Get("Authorization"))
	if m == nil {
		return "", false
	}
	return m[1], true
}

// ResourceMetadataURL is the RFC 9728 protected-resource metadata URL for
// MCP_RESOURCE_URL: the well-known prefix inserted before the resource's
// path, a trailing slash dropped. For https://haruspex.fyi/mcp it is
// https://haruspex.fyi/.well-known/oauth-protected-resource/mcp. It is ""
// when the resource is unset or not a URL.
func (s *Service) ResourceMetadataURL() string {
	u, err := url.Parse(s.validator.bearerResource)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	out := u.Scheme + "://" + u.Host + "/.well-known/oauth-protected-resource" + path
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

// challenge formats a WWW-Authenticate value the way the MCP SDK did:
// error, error_description, scope, resource_metadata, in that order.
func (s *Service) challenge(oauthError, description, scope string) string {
	var parts []string
	if oauthError != "" {
		parts = append(parts, `error="`+oauthError+`"`, `error_description="`+description+`"`)
	}
	parts = append(parts, `scope="`+scope+`"`, `resource_metadata="`+s.ResourceMetadataURL()+`"`)
	return "Bearer " + strings.Join(parts, ", ")
}

// VerifyBearer reads and validates the request's bearer token and applies
// the scope floor: a token with neither haruspex scope is refused. It does
// not look the user up; ResolveBearerRequest does, and AuthenticateBearer
// does both.
//
// Every failure is a *BearerError, in the MCP gate's order: not configured
// (503), no "Bearer <token>" (401), keys unreachable (503 with
// Retry-After), token refused (401), neither scope (403).
func (s *Service) VerifyBearer(ctx context.Context, r *http.Request) (BearerClaims, error) {
	if !s.validator.BearerConfigured() {
		return BearerClaims{}, &BearerError{Kind: ErrNotConfigured, Status: http.StatusServiceUnavailable,
			Message: msgNotConfigured, OAuthError: "unavailable"}
	}
	token, ok := bearerToken(r)
	if !ok {
		return BearerClaims{}, &BearerError{Kind: ErrNoToken, Status: http.StatusUnauthorized,
			Message: msgSignInRequired,
			// No error code: RFC 6750 gives a request without credentials
			// none. The parameter order differs from the other challenges
			// because the original wrote this one by hand.
			Challenge: `Bearer resource_metadata="` + s.ResourceMetadataURL() + `", scope="` + bothScopes + `"`}
	}
	claims, err := s.validator.ValidateBearer(ctx, token)
	switch {
	case errors.Is(err, ErrKeysUnreachable):
		slog.ErrorContext(ctx, "MCP could not fetch identity's keys", "error", err)
		return BearerClaims{}, &BearerError{Kind: ErrKeysUnreachable, Status: http.StatusServiceUnavailable,
			Message: msgIdentityDown, OAuthError: "temporarily_unavailable", RetryAfter: retryAfterSeconds,
			reason: err.Error()}
	case err != nil:
		// The reason is logged and never sent: it would help someone
		// probing with forged tokens.
		slog.InfoContext(ctx, "MCP token refused", "reason", err.Error())
		return BearerClaims{}, &BearerError{Kind: ErrInvalidToken, Status: http.StatusUnauthorized,
			Message: msgTokenNotAccepted, OAuthError: "invalid_token",
			Challenge: s.challenge("invalid_token", msgTokenNotAccepted, bothScopes), reason: err.Error()}
	}
	if !claims.HasScope(ops.ScopeRead) && !claims.HasScope(ops.ScopeWrite) {
		return BearerClaims{}, s.scopeError(msgNeedsAScope, ops.ScopeRead)
	}
	return claims, nil
}

// RequireScope returns nil when the token has scope, else the 403 the MCP
// SDK sent for a tool whose scope the token lacks: "Insufficient scope",
// with a challenge naming the scope needed.
func (s *Service) RequireScope(claims BearerClaims, scope string) error {
	if claims.HasScope(scope) {
		return nil
	}
	return s.scopeError(msgInsufficientScope, scope)
}

func (s *Service) scopeError(message, scope string) *BearerError {
	return &BearerError{Kind: ErrInsufficientScope, Status: http.StatusForbidden,
		Message: message, OAuthError: "insufficient_scope",
		Challenge: s.challenge("insufficient_scope", message, scope)}
}

// ResolveBearerRequest looks up the user a verified token belongs to. The
// refusals are *BearerError: 403 for a subject with no account (with where
// to go and sign in once) and 403 for a deactivated one. A database failure
// is returned as it is.
func (s *Service) ResolveBearerRequest(ctx context.Context, r *http.Request, claims BearerClaims) (*ops.Caller, error) {
	caller, err := s.ResolveBearer(ctx, claims)
	switch {
	case errors.Is(err, ErrUnknownUser):
		return nil, &BearerError{Kind: ErrUnknownUser, Status: http.StatusForbidden, OAuthError: "access_denied",
			Message: fmt.Sprintf("No haruspex account for this sign-in yet. Sign in at %s once, then reconnect.", s.baseURL(r))}
	case errors.Is(err, ErrDeactivated):
		return nil, &BearerError{Kind: ErrDeactivated, Status: http.StatusForbidden, OAuthError: "access_denied",
			Message: msgAccountDeactivated}
	case err != nil:
		return nil, err
	}
	return caller, nil
}

// AuthenticateBearer is the whole MCP gate: VerifyBearer, then
// ResolveBearerRequest. It is what /mcp calls. The caller it returns has
// Bearer set, the token's scopes and the member view, and is never
// impersonating.
func (s *Service) AuthenticateBearer(ctx context.Context, r *http.Request) (*ops.Caller, BearerClaims, error) {
	claims, err := s.VerifyBearer(ctx, r)
	if err != nil {
		return nil, BearerClaims{}, err
	}
	caller, err := s.ResolveBearerRequest(ctx, r, claims)
	if err != nil {
		return nil, BearerClaims{}, err
	}
	return caller, claims, nil
}
