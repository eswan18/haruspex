package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/rules"
)

// The texts the login page shows under "Authentication failed". They travel
// in the redirect's query string, already encoded.
const (
	loginErrFailedToStart  = "/login?error=Failed+to+start+login"
	loginErrMissingCode    = "/login?error=Missing+authorization+code"
	loginErrInvalidState   = "/login?error=Invalid+state"
	loginErrMissingVerify  = "/login?error=Missing+code+verifier"
	loginErrCreateFailed   = "/login?error=Failed+to+create+user"
	loginErrDeactivated    = "/login?error=Account+is+deactivated"
	loginErrAuthentication = "/login?error=Authentication+failed"
)

// redirect answers 307, the status every redirect of the old app used, to
// path on the app's own origin.
func redirect(w http.ResponseWriter, base, path string) {
	w.Header().Set("Location", originOf(base)+path)
	w.WriteHeader(http.StatusTemporaryRedirect)
}

// originOf reduces a base URL to scheme://host, which is what resolving an
// absolute path against it keeps. An unparseable base yields "", leaving a
// relative Location.
func originOf(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// randomHex returns n random bytes as 2n lowercase hex characters.
func (s *Service) randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(s.random, b); err != nil {
		return "", fmt.Errorf("reading random bytes: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// codeChallenge is the PKCE S256 challenge: the unpadded base64url SHA-256 of
// the verifier's ASCII.
func codeChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// handleLogin is GET /oauth/login?returnUrl=...: it starts the authorization
// code flow with PKCE and sends the browser to identity
// (app/oauth/login/route.ts).
func (s *Service) handleLogin(w http.ResponseWriter, r *http.Request) {
	base := s.baseURL(r)
	// The return URL is attacker-controlled; keep it only if it stays on
	// this site.
	returnURL := rules.SafeReturnPath(r.URL.Query().Get("returnUrl"), base)

	state, err := s.randomHex(32)
	var verifier string
	if err == nil {
		// 64 bytes is 128 characters, the most RFC 7636 allows.
		verifier, err = s.randomHex(64)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "Failed to initiate OAuth login", "error", err)
		redirect(w, base, loginErrFailedToStart)
		return
	}

	// redirect_uri is built by plain concatenation and must be byte-for-byte
	// the same here, in the callback's token request, and in identity's
	// registration.
	redirectURI := base + "/oauth/callback"

	s.setCookie(w, cookieState, state, oauthCookieMaxAge)
	s.setCookie(w, cookieVerifier, verifier, oauthCookieMaxAge)
	s.setCookie(w, cookieReturnURL, returnURL, oauthCookieMaxAge)

	// The browser goes to identity's PUBLIC address. No resource, nonce or
	// prompt parameter, as before.
	location := s.cfg.IDPPublicURL + "/oauth/authorize?" + encodeForm(
		formPair{"response_type", "code"},
		formPair{"client_id", s.cfg.IDPClientID},
		formPair{"redirect_uri", redirectURI},
		formPair{"scope", "openid profile email"},
		formPair{"state", state},
		formPair{"code_challenge", codeChallenge(verifier)},
		formPair{"code_challenge_method", "S256"},
	)
	slog.DebugContext(r.Context(), "Initiating OAuth login", "redirectUri", redirectURI, "returnUrl", returnURL)
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusTemporaryRedirect)
}

// handleCallback is GET /oauth/callback: identity sends the browser back
// here with a code, or an error (app/oauth/callback/route.ts). The checks
// run in the old order, and each failure lands on /login with the old text.
//
// Three things here look like mistakes and are kept on purpose:
//
//   - The three oauth_* cookies are cleared only on success. Every failure,
//     the deactivated-account refusal included, leaves them to expire.
//   - A returning user's profile is synced from identity BEFORE the
//     deactivated check, and that check reads the row as it was before the
//     sync. So a refused sign-in still rewrites a deactivated user's email,
//     username, picture and name (issue #253).
//   - A failed sync is logged and otherwise ignored; sign-in goes on.
func (s *Service) handleCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	query := r.URL.Query()
	base := s.baseURL(r)

	if oauthErr := query.Get("error"); oauthErr != "" {
		text := query.Get("error_description")
		if text == "" {
			text = oauthErr
		}
		// These two values come from the query string, so anyone can put
		// anything in them. They are shown on the login page as they are;
		// the page escapes them. The log gets a bounded copy, at warn: any
		// visitor can produce this line, so it is not an error of ours.
		slog.WarnContext(ctx, "OAuth error from IDP",
			"error", logBounded(oauthErr), "errorDescription", logBounded(query.Get("error_description")))
		redirect(w, base, "/login?error="+queryComponent(text))
		return
	}

	code, state := query.Get("code"), query.Get("state")
	if code == "" || state == "" {
		slog.ErrorContext(ctx, "Missing code or state in OAuth callback")
		redirect(w, base, loginErrMissingCode)
		return
	}

	storedState := cookieValue(r, cookieState)
	verifier := cookieValue(r, cookieVerifier)
	// Checked again: the cookie is held by the client, so it is not trusted
	// either.
	returnURL := rules.SafeReturnPath(cookieValue(r, cookieReturnURL), base)

	// A plain comparison, as before. The state is a one-time value the
	// attacker would have to plant in the victim's own cookie jar; timing
	// tells them nothing they could use.
	if storedState == "" || state != storedState {
		slog.ErrorContext(ctx, "OAuth state mismatch", "storedState", presence(storedState))
		redirect(w, base, loginErrInvalidState)
		return
	}
	if verifier == "" {
		slog.ErrorContext(ctx, "Missing code verifier in OAuth callback")
		redirect(w, base, loginErrMissingVerify)
		return
	}

	fail := func(err error) {
		slog.ErrorContext(ctx, "OAuth callback error", "error", err)
		redirect(w, base, loginErrAuthentication)
	}

	tokens, err := s.idp.exchangeCode(ctx, code, verifier, base+"/oauth/callback")
	if err != nil {
		fail(err)
		return
	}
	if tokens.RefreshToken == "" || tokens.ExpiresIn <= 0 {
		fail(errors.New("identity returned an incomplete browser session"))
		return
	}
	// The returned token is held to the same standard as one arriving in a
	// cookie later. The ID token is never used.
	claims, err := s.validator.ValidateSession(ctx, tokens.AccessToken)
	if err != nil {
		fail(fmt.Errorf("validating the access token: %w", err))
		return
	}
	info, err := s.idp.userInfo(ctx, tokens.AccessToken)
	if err != nil {
		fail(err)
		return
	}

	user, err := s.users.FindByIDPSubject(ctx, claims.Subject)
	if err != nil {
		// The old lookup swallowed its errors and reported "not found", so
		// a database failure here goes on to try a create, which then fails
		// as "Failed to create user".
		slog.ErrorContext(ctx, "Failed to look up user by IDP user ID", "error", err, "idpUserId", claims.Subject)
		user = nil
	}

	nameFromIDP := nameFromUserInfo(info)
	username := nonEmpty(claims.Username)
	picture := nonEmpty(&info.Picture)

	if user == nil {
		// First sign-in. The display name is the first of: the IdP's given
		// and family names, the username, the email's local part.
		name := nameFromIDP
		if name == "" {
			name = deref(username)
		}
		if name == "" {
			if claims.Email == nil {
				fail(errors.New("the access token has no email claim to name a new user from"))
				return
			}
			name, _, _ = strings.Cut(*claims.Email, "@")
		}
		var created *ops.User
		if claims.Email == nil {
			// The column is NOT NULL: the original's insert failed here.
			err = errors.New("the access token has no email claim")
		} else {
			created, err = s.users.CreateFromClaims(ctx, NewUser{
				IDPUserID: claims.Subject, Email: *claims.Email, Name: name, Username: username, PictureURL: picture,
			})
		}
		if err != nil || created == nil {
			slog.ErrorContext(ctx, "Failed to create user from IDP", "error", err, "idpUserId", claims.Subject)
			redirect(w, base, loginErrCreateFailed)
			return
		}
		user = created
		slog.InfoContext(ctx, "Created new user from IDP login", "userId", user.ID, "idpUserId", claims.Subject)
	} else {
		sync := ProfileSync{Email: claims.Email, Username: username, PictureURL: picture}
		if nameFromIDP != "" {
			sync.Name = &nameFromIDP
		}
		if err := s.users.SyncFromClaims(ctx, user.ID, sync); err != nil {
			slog.ErrorContext(ctx, "Failed to sync user data from IDP", "error", err, "userId", user.ID)
		}
	}

	// After the sync, on the row as read before it. See the function comment.
	if user.Deactivated() {
		slog.WarnContext(ctx, "Deactivated user attempted IDP login", "userId", user.ID, "idpUserId", claims.Subject)
		redirect(w, base, loginErrDeactivated)
		return
	}

	s.setCookie(w, cookieToken, tokens.AccessToken, refreshTokenMaxAge)
	s.setCookie(w, cookieRefreshToken, tokens.RefreshToken, refreshTokenMaxAge)
	s.clearCookie(w, cookieState)
	s.clearCookie(w, cookieVerifier)
	s.clearCookie(w, cookieReturnURL)

	slog.InfoContext(ctx, "Successful IDP login", "userId", user.ID, "idpUserId", claims.Subject)
	redirect(w, base, returnURL)
}

// queryComponent is encodeURIComponent followed by what parsing the result
// as a URL does to it: the one character encodeURIComponent leaves alone
// that a query string does not is the apostrophe.
func queryComponent(s string) string {
	return strings.ReplaceAll(encodeURIComponent(s), "'", "%27")
}

// maxLoggedQueryValue bounds a query-string value copied into a log line.
// identity's own error codes and descriptions are well under it.
const maxLoggedQueryValue = 200

// logBounded is s cut to maxLoggedQueryValue bytes, on a character boundary,
// with a marker and the full length when anything was cut. The log handler
// quotes what it is given, so line breaks and control characters cannot
// forge a line; this only stops a visitor from writing a long one.
func logBounded(s string) string {
	if len(s) <= maxLoggedQueryValue {
		return s
	}
	cut := maxLoggedQueryValue
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return fmt.Sprintf("%s...[%d bytes in all]", s[:cut], len(s))
}

func presence(v string) string {
	if v == "" {
		return "[missing]"
	}
	return "[present]"
}

// nonEmpty is JavaScript's `value || null` for a string.
func nonEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	v := *s
	return &v
}
