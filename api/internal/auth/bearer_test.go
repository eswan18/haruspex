package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
)

const (
	challengeNoToken = `Bearer resource_metadata="` + testMetadataURL + `", scope="haruspex:read haruspex:write"`
	challengeInvalid = `Bearer error="invalid_token", error_description="Token not accepted", scope="haruspex:read haruspex:write", resource_metadata="` + testMetadataURL + `"`
	challengeFloor   = `Bearer error="insufficient_scope", error_description="This needs haruspex:read or haruspex:write", scope="haruspex:read", resource_metadata="` + testMetadataURL + `"`
	challengeRead    = `Bearer error="insufficient_scope", error_description="Insufficient scope", scope="haruspex:read", resource_metadata="` + testMetadataURL + `"`
	challengeWrite   = `Bearer error="insufficient_scope", error_description="Insufficient scope", scope="haruspex:write", resource_metadata="` + testMetadataURL + `"`
)

func wantChallenge(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	if got := rec.Header().Get("WWW-Authenticate"); got != want {
		t.Fatalf("WWW-Authenticate = %q\nwant               %q", got, want)
	}
}

// Ported from lib/mcp/auth.test.ts "authenticate", through the /api/v1
// middleware, with the statuses and wording of API.md section 1.3.
func TestBearerGate(t *testing.T) {
	t.Run("refuses with 503 when MCP is not configured", func(t *testing.T) {
		for _, mod := range []func(*Config){
			func(c *Config) { c.MCPResourceURL = "" },
			func(c *Config) { c.MCPResourceURL = "   " },
		} {
			a := newApp(t, mod)
			a.addUser(subUser)
			rec := a.do("GET", "/api/v1/echo", withBearer(a.idp.bearerToken(subUser, "haruspex:read")))
			wantError(t, rec, 503, ops.CodeUnknown, "MCP is not configured here")
			if rec.Header().Get("WWW-Authenticate") != "" || rec.Header().Get("Retry-After") != "" {
				t.Fatalf("unexpected headers: %v", rec.Header())
			}
		}
	})

	t.Run("treats a non-Bearer Authorization header as no token", func(t *testing.T) {
		a := newApp(t)
		for _, value := range []string{"Basic dXNlcjpwYXNz", "Bearer", "Bearer ", "Bearer a b", "token abc", ""} {
			rec := a.do("GET", "/api/v1/echo", withHeader("Authorization", value))
			wantError(t, rec, 401, ops.CodeUnauthorized, "Sign in required")
			wantChallenge(t, rec, challengeNoToken)
		}
	})

	t.Run("the scheme is case-insensitive and trailing white space is allowed", func(t *testing.T) {
		a := newApp(t)
		u := a.addUser(subUser)
		token := a.idp.bearerToken(subUser, "haruspex:read")
		for _, value := range []string{"bearer " + token, "BEARER\t" + token + "  "} {
			wantUser(t, a.echo(withHeader("Authorization", value)), u.ID)
		}
	})

	t.Run("refuses a bad token with 401 invalid_token, without echoing it", func(t *testing.T) {
		logs := captureLogs(t)
		a := newApp(t)
		a.addUser(subUser)
		tokens := map[string]string{
			"garbage":         "not-a-real-token-value-0123456789",
			"expired":         a.idp.bearerToken(subUser, "haruspex:read", claim("exp", a.clock.Now().Unix()-1)),
			"a session token": a.idp.sessionToken(subUser),
			"other resource":  a.idp.bearerToken(subUser, "haruspex:read", claim("aud", "https://other.example/mcp")),
			"typ JWT":         a.idp.bearerToken(subUser, "haruspex:read", header("typ", "JWT")),
			"another key":     signES256(t, newKey(t), map[string]any{"alg": "ES256", "typ": "at+jwt", "kid": "key-1"}, map[string]any{"iss": testIssuer, "aud": testResource, "sub": subUser, "client_id": "c", "scope": "haruspex:write", "exp": a.clock.Now().Unix() + 600, "iat": a.clock.Now().Unix()}),
		}
		for name, token := range tokens {
			rec := a.do("GET", "/api/v1/echo", withBearer(token))
			if rec.Code != 401 {
				t.Fatalf("%s: status %d", name, rec.Code)
			}
			wantError(t, rec, 401, ops.CodeUnauthorized, "Token not accepted")
			wantChallenge(t, rec, challengeInvalid)
			assertNoTokenIn(t, rec.Body.String()+strings.Join(rec.Header().Values("WWW-Authenticate"), ""), token)
			assertNoTokenIn(t, logs.String(), token)
		}
		if !strings.Contains(logs.String(), "MCP token refused") {
			t.Fatal("the refusal reason was not logged")
		}
	})

	t.Run("a bad bearer token is refused, never downgraded to anonymous or to the cookie session", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		rec := a.do("GET", "/api/v1/me", withBearer("junk"), withCookie("token", a.idp.sessionToken(subUser)))
		wantError(t, rec, 401, ops.CodeUnauthorized, "Token not accepted")
	})

	t.Run("refuses with 403 insufficient_scope when the token has neither scope", func(t *testing.T) {
		a := newApp(t)
		// Checked before the user lookup: an unknown user with no scope
		// sees this, not the sign-in-once message.
		for _, scope := range []string{"", "openid profile", "haruspex:readonly haruspex", "HARUSPEX:READ"} {
			rec := a.do("GET", "/api/v1/echo", withBearer(a.idp.bearerToken(subUser, scope)))
			wantError(t, rec, 403, ops.CodeUnauthorized, "This needs haruspex:read or haruspex:write")
			wantChallenge(t, rec, challengeFloor)
		}
	})

	t.Run("GET and HEAD need haruspex:read, every other method needs haruspex:write", func(t *testing.T) {
		a := newApp(t)
		u := a.addUser(subUser)
		readOnly := a.idp.bearerToken(subUser, "haruspex:read")
		writeOnly := a.idp.bearerToken(subUser, "haruspex:write")
		json := withHeader("Content-Type", "application/json")

		wantUser(t, a.echo(withBearer(readOnly)), u.ID)
		if rec := a.do("HEAD", "/api/v1/echo", withBearer(readOnly)); rec.Code != 200 {
			t.Fatalf("HEAD with read: %d", rec.Code)
		}
		for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
			rec := a.do(method, "/api/v1/echo", withBearer(readOnly), json)
			wantError(t, rec, 403, ops.CodeUnauthorized, "Insufficient scope")
			wantChallenge(t, rec, challengeWrite)

			if rec := a.do(method, "/api/v1/echo", withBearer(writeOnly), json); rec.Code != 200 {
				t.Fatalf("%s with write: %d %s", method, rec.Code, rec.Body.String())
			}
		}
		rec := a.do("GET", "/api/v1/echo", withBearer(writeOnly))
		wantError(t, rec, 403, ops.CodeUnauthorized, "Insufficient scope")
		wantChallenge(t, rec, challengeRead)
	})

	t.Run("refuses an unknown sub with 403 and says where to sign in", func(t *testing.T) {
		a := newApp(t)
		rec := a.do("GET", "/api/v1/echo", withBearer(a.idp.bearerToken(subUser, "haruspex:read")))
		wantError(t, rec, 403, ops.CodeUnauthorized,
			"No haruspex account for this sign-in yet. Sign in at https://haruspex.test once, then reconnect.")
		if rec.Header().Get("WWW-Authenticate") != "" {
			t.Fatal("an access_denied refusal carries no challenge")
		}
		if a.users.Len() != 0 {
			t.Fatal("a bearer request created a user")
		}
	})

	t.Run("falls back to the request origin when APP_BASE_URL is unset", func(t *testing.T) {
		a := newApp(t, func(c *Config) { c.AppBaseURL = "" })
		rec := a.do("GET", "http://localhost:3000/api/v1/echo", withBearer(a.idp.bearerToken(subUser, "haruspex:read")))
		wantError(t, rec, 403, ops.CodeUnauthorized,
			"No haruspex account for this sign-in yet. Sign in at http://localhost:3000 once, then reconnect.")
	})

	t.Run("refuses a deactivated user with 403", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser, deactivated)
		rec := a.do("GET", "/api/v1/echo", withBearer(a.idp.bearerToken(subUser, "haruspex:read")))
		wantError(t, rec, 403, ops.CodeUnauthorized, "This haruspex account is deactivated.")
	})

	t.Run("returns the caller for a good token: bearer, its scopes, the member view", func(t *testing.T) {
		a := newApp(t)
		u := a.addUser(subAdmin, admin)
		body := a.echo(withBearer(a.idp.bearerToken(subAdmin, "haruspex:read haruspex:write")))
		wantUser(t, body, u.ID)
		scopes, _ := body["scopes"].([]any)
		if body["bearer"] != true || body["view"] != "member" || body["impersonated"] != false ||
			len(scopes) != 2 || scopes[0] != "haruspex:read" || scopes[1] != "haruspex:write" {
			t.Fatalf("caller = %v", body)
		}
	})

	t.Run("a database failure looking the user up is a 500, not a refusal of the token", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		a.users.FindErr = errors.New("connection refused")
		rec := a.do("GET", "/api/v1/echo", withBearer(a.idp.bearerToken(subUser, "haruspex:read")))
		wantError(t, rec, 500, ops.CodeUnknown, "Something went wrong")
	})
}

// Ported from lib/mcp/auth.test.ts "when identity's keys cannot be fetched".
func TestBearerGateWhenKeysCannotBeFetched(t *testing.T) {
	for _, outage := range outages {
		t.Run("answers 503 with Retry-After for "+outage.name, func(t *testing.T) {
			a := newApp(t)
			a.svc.validator.keys.timeout = 100 * time.Millisecond
			a.addUser(subUser)
			token := a.idp.bearerToken(subUser, "haruspex:read")
			if outage.serve == nil {
				a.idp.srv.Close()
			} else {
				a.idp.jwksOverride = outage.serve
			}
			rec := a.do("GET", "/api/v1/echo", withBearer(token))
			wantError(t, rec, 503, ops.CodeUnknown, "The sign-in service (identity) is unreachable. Retry shortly.")
			if rec.Header().Get("Retry-After") != "30" {
				t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
			}
			// Not a 401: that would make an agent restart a sign-in that
			// cannot succeed while identity is down.
			if rec.Header().Get("WWW-Authenticate") != "" {
				t.Fatal("an outage must not carry a bearer challenge")
			}
		})
	}

	t.Run("still answers 401 when no key matches the token's kid", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		rec := a.do("GET", "/api/v1/echo", withBearer(a.idp.bearerToken(subUser, "haruspex:read", header("kid", "unknown"))))
		wantError(t, rec, 401, ops.CodeUnauthorized, "Token not accepted")
	})

	t.Run("still answers 401 for a token signed by another key", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		h, c := a.idp.sessionParts(subUser, claim("aud", testResource), claim("scope", "haruspex:read"))
		rec := a.do("GET", "/api/v1/echo", withBearer(signES256(t, newKey(t), h, c)))
		wantError(t, rec, 401, ops.CodeUnauthorized, "Token not accepted")
	})
}

// What the MCP package gets from the shared gate.
func TestAuthenticateBearerForMCP(t *testing.T) {
	a := newApp(t)
	u := a.addUser(subUser)
	request := func(authz string) *http.Request {
		r := httptest.NewRequest("POST", "/mcp", nil)
		if authz != "" {
			r.Header.Set("Authorization", authz)
		}
		return r
	}
	ctx := context.Background()

	caller, claims, err := a.svc.AuthenticateBearer(ctx, request("Bearer "+a.idp.bearerToken(subUser, "haruspex:read")))
	if err != nil {
		t.Fatal(err)
	}
	if caller.User.ID != u.ID || !caller.Bearer || caller.View != ops.ViewMember || caller.Impersonator != nil ||
		!caller.HasScope(ops.ScopeRead) || caller.HasScope(ops.ScopeWrite) || claims.ClientID != "mcp-client-1" {
		t.Fatalf("caller = %+v, claims = %+v", caller, claims)
	}
	// The MCP gate has no per-method scope rule; its per-tool rule is this.
	if err := a.svc.RequireScope(claims, ops.ScopeRead); err != nil {
		t.Fatal(err)
	}
	var scopeErr *BearerError
	if err := a.svc.RequireScope(claims, ops.ScopeWrite); !errors.As(err, &scopeErr) ||
		!errors.Is(err, ErrInsufficientScope) || scopeErr.Status != 403 || scopeErr.Challenge != challengeWrite ||
		scopeErr.OAuthError != "insufficient_scope" || scopeErr.Message != "Insufficient scope" {
		t.Fatalf("RequireScope = %+v", err)
	}

	cases := []struct {
		name       string
		authz      string
		kind       error
		status     int
		oauthError string
		message    string
		challenge  string
	}{
		{"no token", "", ErrNoToken, 401, "", "Sign in required", challengeNoToken},
		{"bad token", "Bearer nope", ErrInvalidToken, 401, "invalid_token", "Token not accepted", challengeInvalid},
		{"no scope", "Bearer " + a.idp.bearerToken(subUser, "openid"), ErrInsufficientScope, 403, "insufficient_scope",
			"This needs haruspex:read or haruspex:write", challengeFloor},
		{"unknown user", "Bearer " + a.idp.bearerToken(subOther, "haruspex:read"), ErrUnknownUser, 403, "access_denied",
			"No haruspex account for this sign-in yet. Sign in at https://haruspex.test once, then reconnect.", ""},
	}
	for _, tc := range cases {
		_, _, err := a.svc.AuthenticateBearer(ctx, request(tc.authz))
		var refusal *BearerError
		if !errors.As(err, &refusal) || !errors.Is(err, tc.kind) {
			t.Fatalf("%s: err = %v", tc.name, err)
		}
		if refusal.Status != tc.status || refusal.OAuthError != tc.oauthError || refusal.Message != tc.message || refusal.Challenge != tc.challenge {
			t.Errorf("%s: refusal = %+v", tc.name, refusal)
		}
	}

	if got := a.svc.ResourceMetadataURL(); got != testMetadataURL {
		t.Fatalf("ResourceMetadataURL() = %q", got)
	}
	// "puts the metadata URL under the well-known prefix", with and without
	// a trailing slash on the resource.
	b := newApp(t, func(c *Config) { c.MCPResourceURL = "https://haruspex.test/mcp/" })
	if got := b.svc.ResourceMetadataURL(); got != testMetadataURL {
		t.Fatalf("ResourceMetadataURL() with a trailing slash = %q", got)
	}
}

// Bearer requests are exempt from the same-origin rule, and ONLY because
// their cookies are ignored. These two tests are the two halves.
func TestCrossSiteExemptionMatchesCookieIgnoring(t *testing.T) {
	a := newApp(t)
	adminUser := a.addUser(subAdmin, admin)
	a.addUser(subUser)
	session := a.idp.sessionToken(subAdmin)
	json := withHeader("Content-Type", "application/json")

	t.Run("a cookie POST with no Origin is refused", func(t *testing.T) {
		rec := a.do("POST", "/api/v1/echo", json, withCookie("token", session))
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), "Cross-site request refused") {
			t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("a bearer POST with no Origin is served", func(t *testing.T) {
		rec := a.do("POST", "/api/v1/echo", json, withBearer(a.idp.bearerToken(subUser, "haruspex:write")))
		if rec.Code != 200 {
			t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
		}
	})

	// The attack the pairing prevents: a cross-site page cannot set
	// Authorization without a preflight, but if some request did arrive
	// with a junk Authorization header AND the victim's cookies, it must
	// not be served as the victim.
	t.Run("any Authorization header, however malformed, means the cookies are not used", func(t *testing.T) {
		for _, value := range []string{"", "x", "Basic abc", "Bearer", "Bearer junk"} {
			req := httptest.NewRequest("POST", "/api/v1/echo", nil)
			req.Header["Authorization"] = []string{value}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", "https://evil.example")
			req.AddCookie(&http.Cookie{Name: "token", Value: session})
			if !HasAuthorization(req) {
				t.Fatalf("HasAuthorization(%q) = false", value)
			}
			rec := httptest.NewRecorder()
			a.handler.ServeHTTP(rec, req)
			if rec.Code != 401 {
				t.Fatalf("Authorization %q: status %d body %s (admin id %d must not appear)", value, rec.Code, rec.Body.String(), adminUser.ID)
			}
		}
	})

	t.Run("no Authorization header: not exempt", func(t *testing.T) {
		if HasAuthorization(httptest.NewRequest("POST", "/api/v1/echo", nil)) {
			t.Fatal("HasAuthorization = true for a request without the header")
		}
	})
}
