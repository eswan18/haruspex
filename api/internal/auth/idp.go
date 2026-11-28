package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// refreshTimeout is how long a refresh waits on identity (the old
	// REFRESH_TIMEOUT_MS). Short on purpose: it is on the path of a page
	// load.
	refreshTimeout = 3 * time.Second
	// signInCallTimeout bounds the code exchange and the userinfo call. The
	// old code had no timeout on either; a Go client without one can hold a
	// request open for as long as identity does.
	signInCallTimeout = 15 * time.Second
	// idpMaxBytes bounds any response body read from identity.
	idpMaxBytes = 1 << 20
)

// errRefreshRejected means identity has decided the grant is finished
// (the old RefreshTokenRejectedError). It is the only refresh failure that
// ends a session.
var errRefreshRejected = errors.New("refresh token rejected by identity")

// retryableOAuthErrors are the token-endpoint error codes that do NOT mean
// "this grant is finished". invalid_client is here because it means our own
// client id or secret is wrong: ending everyone's session would not fix
// that, and they could not sign back in anyway.
var retryableOAuthErrors = map[string]bool{
	"server_error":            true,
	"temporarily_unavailable": true,
	"invalid_client":          true,
}

// tokenResponse is the part of identity's token response that is used. The
// ID token, token_type and scope are ignored, as before.
type tokenResponse struct {
	AccessToken  string
	ExpiresIn    int
	RefreshToken string
}

// userInfo is the part of /oauth/userinfo that is used.
type userInfo struct {
	GivenName  string `json:"given_name"`
	FamilyName string `json:"family_name"`
	Picture    string `json:"picture"`
}

// idpClient makes the server-to-server calls to identity. All of them go to
// IDP_BASE_URL (the in-cluster address); only the browser's authorize
// redirect and the expected issuer use IDP_PUBLIC_URL.
type idpClient struct {
	baseURL      string
	clientID     string
	clientSecret string
	http         *http.Client
	// refreshWait overrides refreshTimeout when set (tests).
	refreshWait time.Duration
}

// formPair is one field of a form body. Bodies are built in a fixed order
// with the browser's encoding so they are byte-for-byte what the old client
// sent.
type formPair struct{ name, value string }

func encodeForm(pairs ...formPair) string {
	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(formEncode(p.name))
		b.WriteByte('=')
		b.WriteString(formEncode(p.value))
	}
	return b.String()
}

func (c *idpClient) postToken(ctx context.Context, body string) (status int, respBody []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/oauth/token", strings.NewReader(body))
	if err != nil {
		return 0, nil, fmt.Errorf("building the token request: %w", err)
	}
	// Client authentication is client_secret_post: the credentials are in
	// the body and there is no Authorization header.
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("calling identity's token endpoint: %w", scrubURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err = io.ReadAll(io.LimitReader(resp.Body, idpMaxBytes))
	if err != nil {
		return 0, nil, fmt.Errorf("reading identity's token response: %w", err)
	}
	return resp.StatusCode, respBody, nil
}

// exchangeCode swaps an authorization code for tokens.
func (c *idpClient) exchangeCode(ctx context.Context, code, verifier, redirectURI string) (tokenResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, signInCallTimeout)
	defer cancel()
	status, body, err := c.postToken(ctx, encodeForm(
		formPair{"grant_type", "authorization_code"},
		formPair{"code", code},
		formPair{"redirect_uri", redirectURI},
		formPair{"client_id", c.clientID},
		formPair{"client_secret", c.clientSecret},
		formPair{"code_verifier", verifier},
	))
	if err != nil {
		return tokenResponse{}, err
	}
	if status < 200 || status > 299 {
		return tokenResponse{}, fmt.Errorf("exchanging the code for tokens: identity answered %d%s", status, oauthErrorSuffix(body))
	}
	tokens, err := parseTokenResponse(body)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("exchanging the code for tokens: %w", err)
	}
	return tokens, nil
}

// refresh spends a refresh token. It returns errRefreshRejected only when
// identity has answered with an OAuth error that is a decision about this
// grant; every other failure (a timeout, a network error, 5xx, 429, a body
// that cannot be read as an OAuth error, a 2xx without a usable token) is a
// different error, because the caller must not end a session over an outage.
//
// The test is "a string error code that is not one of the retryable three",
// not "is it invalid_grant": identity also answers invalid_scope and
// invalid_request for grants that will never work, and treating those as
// retryable would pin the reader in a loop.
func (c *idpClient) refresh(ctx context.Context, refreshToken string) (tokenResponse, error) {
	wait := refreshTimeout
	if c.refreshWait > 0 {
		wait = c.refreshWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	status, body, err := c.postToken(ctx, encodeForm(
		formPair{"grant_type", "refresh_token"},
		formPair{"refresh_token", refreshToken},
		formPair{"client_id", c.clientID},
		formPair{"client_secret", c.clientSecret},
	))
	if err != nil {
		return tokenResponse{}, err
	}
	if status < 200 || status > 299 {
		if code, ok := oauthErrorCode(body); ok && !retryableOAuthErrors[code] {
			return tokenResponse{}, fmt.Errorf("%w: %s", errRefreshRejected, safeCode(code))
		}
		return tokenResponse{}, fmt.Errorf("refreshing the token: identity answered %d%s", status, oauthErrorSuffix(body))
	}
	tokens, err := parseTokenResponse(body)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("refreshing the token: %w", err)
	}
	// The proxy's own check: a success without both of these is identity
	// misbehaving, not a verdict.
	if tokens.AccessToken == "" || tokens.ExpiresIn == 0 {
		return tokenResponse{}, errors.New("refreshing the token: identity returned an invalid token response")
	}
	return tokens, nil
}

// userInfo fetches the profile fields the access token is allowed to see.
func (c *idpClient) userInfo(ctx context.Context, accessToken string) (userInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, signInCallTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/oauth/userinfo", nil)
	if err != nil {
		return userInfo{}, fmt.Errorf("building the userinfo request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return userInfo{}, fmt.Errorf("calling identity's userinfo endpoint: %w", scrubURLError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, idpMaxBytes))
	if err != nil {
		return userInfo{}, fmt.Errorf("reading identity's userinfo response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return userInfo{}, fmt.Errorf("fetching user info: identity answered %d", resp.StatusCode)
	}
	// Decoded loosely: a member of the wrong type is treated as absent, as
	// the untyped original effectively did.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return userInfo{}, errors.New("fetching user info: the response is not a JSON object")
	}
	return userInfo{
		GivenName:  deref(stringClaim(raw, "given_name")),
		FamilyName: deref(stringClaim(raw, "family_name")),
		Picture:    deref(stringClaim(raw, "picture")),
	}, nil
}

func parseTokenResponse(body []byte) (tokenResponse, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		// The body is not quoted: on a success it would contain tokens.
		return tokenResponse{}, errors.New("identity's token response is not a JSON object")
	}
	out := tokenResponse{
		AccessToken:  deref(stringClaim(raw, "access_token")),
		RefreshToken: deref(stringClaim(raw, "refresh_token")),
	}
	if n, ok := numberClaim(raw["expires_in"]); ok && n > 0 {
		out.ExpiresIn = int(n)
	}
	return out, nil
}

// oauthErrorCode reads {"error": "<code>"} from an error body. Anything else
// (not JSON, not an object, error not a string) is "no decision".
func oauthErrorCode(body []byte) (string, bool) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		return "", false
	}
	code := stringClaim(raw, "error")
	if code == nil {
		return "", false
	}
	return *code, true
}

// oauthErrorSuffix names the OAuth error code for a log line. The body
// itself is never logged.
func oauthErrorSuffix(body []byte) string {
	if code, ok := oauthErrorCode(body); ok {
		return " (" + safeCode(code) + ")"
	}
	return ""
}

// safeCode keeps an error code from identity short and plain before it goes
// into an error message and from there into a log.
func safeCode(code string) string {
	const max = 64
	var b strings.Builder
	for _, r := range code {
		if b.Len() >= max {
			break
		}
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// scrubURLError strips the request URL from a transport error. The URLs here
// carry no secrets, but nothing is lost by keeping them out of logs.
func scrubURLError(err error) error {
	type urlError interface{ Unwrap() error }
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return errors.New("timed out")
	}
	if u, ok := err.(urlError); ok && u.Unwrap() != nil {
		return u.Unwrap()
	}
	return err
}

// nameFromUserInfo joins the given and family names, each trimmed, dropping
// empties; "" when there is neither (buildNameFromUserInfo).
func nameFromUserInfo(info userInfo) string {
	var parts []string
	for _, p := range []string{info.GivenName, info.FamilyName} {
		if t := jsTrim(p); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}
