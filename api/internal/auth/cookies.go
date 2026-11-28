package auth

import (
	"net/http"
	"net/url"
)

// Cookie names. All are Path=/, HttpOnly, SameSite=Lax, Secure only in
// production, and none sets Domain (platform.md section 2.1).
const (
	cookieToken        = "token"               // identity's access token, verbatim
	cookieRefreshToken = "refresh_token"       // identity's refresh token, verbatim
	cookieBackoff      = "refresh_backoff"     // "1" while refreshes are paused
	cookieImpersonate  = "impersonate"         // see signImpersonation
	cookieState        = "oauth_state"         // sign-in in progress
	cookieVerifier     = "oauth_code_verifier" // sign-in in progress
	cookieReturnURL    = "oauth_return_url"    // sign-in in progress
)

// Cookie lifetimes, in seconds.
const (
	// refreshTokenMaxAge matches identity's refresh-token lifetime by
	// convention only.
	refreshTokenMaxAge = 30 * 24 * 60 * 60
	backoffMaxAge      = 30
	oauthCookieMaxAge  = 600
	impersonateMaxAge  = 3600
)

// setCookie writes a cookie with the attributes every cookie here shares.
// maxAge 0 writes no Max-Age at all (a browser-session cookie), which is
// what the old code produced when identity sent no expires_in.
//
// The value is percent-encoded with encodeURIComponent, as the old
// framework's cookie jar did, so a value with characters a cookie cannot
// carry (a return path with a space or a quote, an opaque refresh token with
// "+" or "=") survives the round trip. cookieValue undoes it.
func (s *Service) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    encodeURIComponent(value),
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.cfg.Production(),
		SameSite: http.SameSiteLaxMode,
	})
}

// clearCookie expires a cookie: empty value, Max-Age=0, same attributes.
func (s *Service) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1, // net/http writes this as Max-Age=0
		HttpOnly: true,
		Secure:   s.cfg.Production(),
		SameSite: http.SameSiteLaxMode,
	})
}

// cookieValue returns the decoded value of a request cookie, or "" when it
// is absent or empty (the old code treated the two alike).
func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	if decoded, err := url.PathUnescape(c.Value); err == nil {
		return decoded
	}
	return c.Value
}

// hasCookie reports whether the cookie is present at all, even empty.
func hasCookie(r *http.Request, name string) bool {
	_, err := r.Cookie(name)
	return err == nil
}
