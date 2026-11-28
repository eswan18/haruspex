package httpx

import (
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// msgCrossSite is the one message of every refusal (API.md section 1.4):
// a wrong content type and a missing or foreign origin are refused alike.
// New surface: the old app relied on Next's own server-action origin check.
const msgCrossSite = "Cross-site request refused"

// CrossSite is the check API.md section 1.4 requires of every non-GET request
// to the JSON API: it must carry Content-Type: application/json (even with no
// body) and, unless Exempt says otherwise, say it is same-origin, through
// Sec-Fetch-Site or Origin.
//
// Session cookies are SameSite=Lax, which already keeps them off cross-site
// POSTs; this is the second lock. A form on another site cannot send
// application/json without a preflight, and this app answers no preflight.
type CrossSite struct {
	// AllowedOrigin is the app's own public origin (APP_BASE_URL), e.g.
	// "https://haruspex.fyi". When empty, an Origin header is compared with
	// the request's Host instead, which is right for local development but
	// not behind a proxy that rewrites Host.
	AllowedOrigin string
	// Exempt, when set, lets a request skip the ORIGIN half of the check
	// only: the Origin / Sec-Fetch-Site requirement. API.md section 1.4
	// grants that to requests carrying an Authorization header, which do not
	// ride on cookies. The Content-Type requirement is never skipped, so a
	// bearer request still has to send application/json, body or no body.
	Exempt func(*http.Request) bool
}

// Check reports why r must be refused, or nil. GET and HEAD always pass:
// they must not change anything.
func (c CrossSite) Check(r *http.Request) *ops.Error {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return nil
	}

	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return ops.Unauthorized(msgCrossSite)
	}
	if c.Exempt != nil && c.Exempt(r) {
		return nil
	}

	fetchSite := r.Header.Get("Sec-Fetch-Site")
	origin := r.Header.Get("Origin")
	if fetchSite == "" && origin == "" {
		return ops.Unauthorized(msgCrossSite)
	}
	// Whichever headers are present must each say same-origin. A browser
	// sends both and they agree; disagreement means something is forged.
	if fetchSite != "" && fetchSite != "same-origin" {
		return ops.Unauthorized(msgCrossSite)
	}
	if origin != "" && !c.sameOrigin(origin, r) {
		return ops.Unauthorized(msgCrossSite)
	}
	return nil
}

func (c CrossSite) sameOrigin(origin string, r *http.Request) bool {
	got, err := url.Parse(origin)
	if err != nil || got.Host == "" {
		return false // includes the literal "null" origin
	}
	if c.AllowedOrigin != "" {
		want, err := url.Parse(c.AllowedOrigin)
		if err != nil {
			return false
		}
		return strings.EqualFold(got.Scheme, want.Scheme) && strings.EqualFold(got.Host, want.Host)
	}
	// TLS ends before the pod, so the request's own scheme is unknowable
	// here; the host is the comparison that means something.
	return strings.EqualFold(got.Host, r.Host)
}

// Middleware refuses requests that fail Check with 403 UNAUTHORIZED
// "Cross-site request refused", before authentication and the handler. It is
// always 403, never 401 (what WriteError would pick for an anonymous caller),
// because signing in again would not help.
func (c CrossSite) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refusal := c.Check(r); refusal != nil {
			writeEnvelope(w, http.StatusForbidden, refusal)
			return
		}
		next.ServeHTTP(w, r)
	})
}
