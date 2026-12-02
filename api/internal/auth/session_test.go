package auth

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
)

const (
	subAdmin = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	subUser  = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	subOther = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
)

func (a *app) echo(opts ...reqOpt) map[string]any {
	a.t.Helper()
	rec := a.do("GET", "/api/v1/echo", opts...)
	if rec.Code != http.StatusOK {
		a.t.Fatalf("echo: status %d: %s", rec.Code, rec.Body.String())
	}
	return decodeBody(a.t, rec)
}

func wantAnonymous(t *testing.T, body map[string]any) {
	t.Helper()
	if body["anonymous"] != true {
		t.Fatalf("caller = %v, want anonymous", body)
	}
}

func wantUser(t *testing.T, body map[string]any, id int64) {
	t.Helper()
	if body["anonymous"] != false || body["user_id"] != float64(id) {
		t.Fatalf("caller = %v, want user %d", body, id)
	}
}

// Ported from lib/get-user.test.ts "getUserFromCookies - IDP Token Support".
func TestSessionCookie(t *testing.T) {
	t.Run("when no token cookie exists: anonymous", func(t *testing.T) {
		a := newApp(t)
		wantAnonymous(t, a.echo())
		if a.idp.hits() != 0 {
			t.Fatal("identity was contacted for a request with no session")
		}
	})

	t.Run("should return user when IDP token is valid", func(t *testing.T) {
		a := newApp(t)
		u := a.addUser(subUser)
		body := a.echo(withCookie("token", a.idp.sessionToken(subUser)))
		wantUser(t, body, u.ID)
		if body["bearer"] != false || body["view"] != "rls" || body["impersonated"] != false {
			t.Fatalf("caller = %v", body)
		}
	})

	t.Run("should return null for deactivated user with IDP token", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser, deactivated)
		wantAnonymous(t, a.echo(withCookie("token", a.idp.sessionToken(subUser))))
	})

	t.Run("should return null when IDP token validation fails", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		for name, token := range map[string]string{
			"garbage":        "not-a-jwt",
			"wrong audience": a.idp.sessionToken(subUser, claim("aud", "ethanswan:sensibility")),
			"wrong issuer":   a.idp.sessionToken(subUser, claim("iss", "https://evil.example")),
			"expired":        a.idp.sessionToken(subUser, claim("exp", a.clock.Now().Unix()-5)),
			"forged":         signES256(t, newKey(t), map[string]any{"alg": "ES256", "kid": "key-1"}, map[string]any{"iss": testIssuer, "aud": testAudience, "sub": subUser, "exp": a.clock.Now().Unix() + 600}),
			"an MCP token":   a.idp.bearerToken(subUser, "haruspex:read haruspex:write"),
		} {
			rec := a.do("GET", "/api/v1/echo", withCookie("token", token))
			if rec.Code != 200 {
				t.Fatalf("%s: an invalid cookie must never be an error by itself; got %d", name, rec.Code)
			}
			wantAnonymous(t, decodeBody(t, rec))
		}
	})

	// T3 / quirk 10: the old gate passed any unexpired-looking token because
	// it only read exp. Every request now verifies the signature.
	t.Run("a syntactically valid JWT with a future exp and no real signature is anonymous", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		h, c := a.idp.sessionParts(subUser)
		wantAnonymous(t, a.echo(withCookie("token", b64JSON(t, h)+"."+b64JSON(t, c)+".c2ln")))
	})

	t.Run("a subject with no account is anonymous", func(t *testing.T) {
		a := newApp(t)
		wantAnonymous(t, a.echo(withCookie("token", a.idp.sessionToken(subUser))))
		if a.users.Len() != 0 {
			t.Fatal("a session request created a user")
		}
	})

	t.Run("a user deactivated mid-session is anonymous at their next request", func(t *testing.T) {
		a := newApp(t)
		u := a.addUser(subUser)
		token := a.idp.sessionToken(subUser)
		wantUser(t, a.echo(withCookie("token", token)), u.ID)

		now := a.clock.Now()
		a.users.Update(u.ID, func(u *ops.User) { u.DeactivatedAt = &now })
		wantAnonymous(t, a.echo(withCookie("token", token)))

		a.users.Update(u.ID, func(u *ops.User) { u.DeactivatedAt = nil })
		wantUser(t, a.echo(withCookie("token", token)), u.ID)
	})

	// Quirk 13, kept: an unreachable identity looks like "signed out" to a
	// cookie session. It is now at least logged.
	t.Run("identity's keys unreachable: anonymous, and logged as an outage", func(t *testing.T) {
		logs := captureLogs(t)
		a := newApp(t)
		a.addUser(subUser)
		token := a.idp.sessionToken(subUser)
		a.idp.jwksOverride = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }
		rec := a.do("GET", "/api/v1/echo", withCookie("token", token))
		if rec.Code != 200 {
			t.Fatalf("status = %d", rec.Code)
		}
		wantAnonymous(t, decodeBody(t, rec))
		if !strings.Contains(logs.String(), "identity's keys are unreachable") {
			t.Fatalf("log = %s", logs.String())
		}
		assertNoTokenIn(t, logs.String(), token)
	})

	// CHANGED ON PURPOSE (DECISIONS 71): the old code went on as nobody,
	// which showed a signed-in reader the signed-out view of what they
	// asked for. The request now fails, and says nothing of the cause.
	t.Run("a database failure fails the request; it is not anonymous", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		a.users.FindErr = errors.New("connection refused")
		rec := a.do("GET", "/api/v1/echo", withCookie("token", a.idp.sessionToken(subUser)))
		if rec.Code != 500 {
			t.Fatalf("status = %d, want 500", rec.Code)
		}
		if body := rec.Body.String(); !strings.Contains(body, `"UNKNOWN_ERROR"`) || strings.Contains(body, "connection refused") {
			t.Fatalf("body = %s", body)
		}
	})

	t.Run("IDP_AUDIENCE unset: nobody has a session", func(t *testing.T) {
		logs := captureLogs(t)
		a := newApp(t, func(c *Config) { c.IDPAudience = "" })
		a.addUser(subUser)
		wantAnonymous(t, a.echo(withCookie("token", a.idp.sessionToken(subUser))))
		if !strings.Contains(logs.String(), "IDP_AUDIENCE is not set") {
			t.Fatal("the misconfiguration was not announced at start")
		}
	})

	t.Run("every /api/v1 response says no-store", func(t *testing.T) {
		a := newApp(t)
		for _, path := range []string{"/api/v1/me", "/api/v1/config", "/api/v1/nope"} {
			if got := a.do("GET", path).Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("%s: Cache-Control = %q", path, got)
			}
		}
	})
}

func TestActiveDays(t *testing.T) {
	t.Run("records one active day per user per UTC day, for cookie sessions only", func(t *testing.T) {
		a := newApp(t)
		u := a.addUser(subUser)
		token := a.idp.sessionToken(subUser)
		for i := 0; i < 5; i++ {
			a.echo(withCookie("token", token))
		}
		a.echo(withBearer(a.idp.bearerToken(subUser, "haruspex:read")))
		a.svc.Wait()
		if got := a.users.ActiveDayWrites(u.ID, "2026-11-28"); got != 1 {
			t.Fatalf("active day written %d times, want 1", got)
		}

		a.clock.Advance(13 * time.Hour) // past midnight UTC
		a.echo(withCookie("token", a.idp.sessionToken(subUser)))
		a.svc.Wait()
		if got := a.users.ActiveDayWrites(u.ID, "2026-11-29"); got != 1 {
			t.Fatalf("next day written %d times, want 1", got)
		}
	})

	t.Run("an anonymous or bearer request records nothing", func(t *testing.T) {
		a := newApp(t)
		u := a.addUser(subUser)
		a.echo()
		a.echo(withCookie("token", "junk"))
		a.echo(withBearer(a.idp.bearerToken(subUser, "haruspex:read")))
		a.svc.Wait()
		if got := a.users.ActiveDayWrites(u.ID, "2026-11-28"); got != 0 {
			t.Fatalf("written %d times, want 0", got)
		}
	})

	t.Run("a failed write is retried by a later request", func(t *testing.T) {
		a := newApp(t)
		u := a.addUser(subUser)
		token := a.idp.sessionToken(subUser)
		a.users.ActiveDayErr = errors.New("database is down")
		wantUser(t, a.echo(withCookie("token", token)), u.ID) // the request is unaffected
		a.svc.Wait()
		a.users.mu.Lock()
		a.users.ActiveDayErr = nil
		a.users.mu.Unlock()
		a.echo(withCookie("token", token))
		a.svc.Wait()
		if got := a.users.ActiveDayWrites(u.ID, "2026-11-28"); got != 1 {
			t.Fatalf("written %d times, want 1", got)
		}
	})
}

func impersonateToken(t *testing.T, secret string, userID, adminID int64, at time.Time) string {
	t.Helper()
	token, err := signImpersonation(secret, userID, adminID, at)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// Ported from lib/get-user.test.ts "impersonation".
func TestImpersonationResolution(t *testing.T) {
	setup := func(t *testing.T) (*app, ops.User, ops.User, string) {
		a := newApp(t)
		adminUser := a.addUser(subAdmin, admin)
		target := a.addUser(subUser)
		return a, adminUser, target, a.idp.sessionToken(subAdmin)
	}
	me := func(a *app, opts ...reqOpt) map[string]any {
		rec := a.do("GET", "/api/v1/me", opts...)
		if rec.Code != 200 {
			a.t.Fatalf("/me status %d", rec.Code)
		}
		return decodeBody(a.t, rec)
	}

	t.Run("should return impersonated user when admin has valid impersonation cookie", func(t *testing.T) {
		a, adminUser, target, token := setup(t)
		cookie := impersonateToken(t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now())
		body := a.echo(withCookie("token", token), withCookie("impersonate", cookie))
		wantUser(t, body, target.ID)
		if body["impersonated"] != true || body["real_user_id"] != float64(adminUser.ID) || body["is_admin"] != false {
			t.Fatalf("caller = %v", body)
		}
		got := me(a, withCookie("token", token), withCookie("impersonate", cookie))
		if got["impersonating"] != true || got["user"].(map[string]any)["id"] != float64(target.ID) ||
			got["user"].(map[string]any)["is_admin"] != false {
			t.Fatalf("/me = %v", got)
		}
	})

	t.Run("activity is recorded for the admin, not the target", func(t *testing.T) {
		a, adminUser, target, token := setup(t)
		cookie := impersonateToken(t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now())
		a.echo(withCookie("token", token), withCookie("impersonate", cookie))
		a.svc.Wait()
		if a.users.ActiveDayWrites(adminUser.ID, "2026-11-28") != 1 || a.users.ActiveDayWrites(target.ID, "2026-11-28") != 0 {
			t.Fatal("the active day went to the wrong user")
		}
	})

	t.Run("a target who has since become an admin is not impersonated", func(t *testing.T) {
		a, adminUser, target, token := setup(t)
		cookie := impersonateToken(t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now())
		// The cookie was issued while the target was an ordinary user.
		a.users.Update(target.ID, func(u *ops.User) { u.IsAdmin = true })
		body := a.echo(withCookie("token", token), withCookie("impersonate", cookie))
		wantUser(t, body, adminUser.ID)
		if body["impersonated"] != false {
			t.Fatalf("caller = %v", body)
		}
	})

	ignored := []struct {
		name   string
		cookie func(a *app, adminUser, target ops.User) string
	}{
		{"should return real user when impersonation token is invalid", func(a *app, adminUser, target ops.User) string {
			return fmt.Sprintf("%d:%d:%d:%s", target.ID, adminUser.ID, a.clock.Now().UnixMilli(), strings.Repeat("ab", 32))
		}},
		{"should return real user when impersonation token has wrong admin ID", func(a *app, adminUser, target ops.User) string {
			return impersonateToken(a.t, testJWTSecret, target.ID, adminUser.ID+100, a.clock.Now())
		}},
		{"should return real user when impersonation token is expired", func(a *app, adminUser, target ops.User) string {
			return impersonateToken(a.t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now().Add(-time.Hour-time.Millisecond))
		}},
		{"signed with another secret", func(a *app, adminUser, target ops.User) string {
			return impersonateToken(a.t, "some-other-secret", target.ID, adminUser.ID, a.clock.Now())
		}},
		{"a valid signature moved onto another target", func(a *app, adminUser, target ops.User) string {
			good := impersonateToken(a.t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now())
			parts := strings.Split(good, ":")
			return fmt.Sprintf("%d:%s:%s:%s", target.ID+1, parts[1], parts[2], parts[3])
		}},
		{"a valid signature with the timestamp pushed forward", func(a *app, adminUser, target ops.User) string {
			old := impersonateToken(a.t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now().Add(-2*time.Hour))
			parts := strings.Split(old, ":")
			return fmt.Sprintf("%s:%s:%d:%s", parts[0], parts[1], a.clock.Now().UnixMilli(), parts[3])
		}},
		{"three parts", func(a *app, adminUser, target ops.User) string {
			return fmt.Sprintf("%d:%d:%d", target.ID, adminUser.ID, a.clock.Now().UnixMilli())
		}},
		{"five parts", func(a *app, adminUser, target ops.User) string {
			return impersonateToken(a.t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now()) + ":extra"
		}},
		{"a field that is not a number", func(a *app, adminUser, target ops.User) string {
			return "x:" + strings.SplitN(impersonateToken(a.t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now()), ":", 2)[1]
		}},
		{"a signature that is not hex", func(a *app, adminUser, target ops.User) string {
			return fmt.Sprintf("%d:%d:%d:%s", target.ID, adminUser.ID, a.clock.Now().UnixMilli(), strings.Repeat("zz", 32))
		}},
		{"a truncated signature", func(a *app, adminUser, target ops.User) string {
			good := impersonateToken(a.t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now())
			return good[:len(good)-2]
		}},
		{"an empty signature", func(a *app, adminUser, target ops.User) string {
			return fmt.Sprintf("%d:%d:%d:", target.ID, adminUser.ID, a.clock.Now().UnixMilli())
		}},
	}
	for _, tc := range ignored {
		t.Run(tc.name, func(t *testing.T) {
			a, adminUser, target, token := setup(t)
			cookie := tc.cookie(a, adminUser, target)
			rec := a.do("GET", "/api/v1/echo", withCookie("token", token), withCookie("impersonate", cookie))
			body := decodeBody(t, rec)
			wantUser(t, body, adminUser.ID)
			if body["impersonated"] != false {
				t.Fatalf("caller = %v", body)
			}
			// Quirk 21: the bad cookie is ignored, not cleared.
			if len(rec.Header().Values("Set-Cookie")) != 0 {
				t.Fatalf("cookies were changed: %v", rec.Header().Values("Set-Cookie"))
			}
			if got := me(a, withCookie("token", token), withCookie("impersonate", cookie)); got["impersonating"] != false {
				t.Fatalf("/me = %v", got)
			}
		})
	}

	t.Run("the cookie is good for exactly one hour", func(t *testing.T) {
		a, adminUser, target, _ := setup(t)
		cookie := impersonateToken(t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now())
		a.clock.Advance(time.Hour)
		wantUser(t, a.echo(withCookie("token", a.idp.sessionToken(subAdmin)), withCookie("impersonate", cookie)), target.ID)
		a.clock.Advance(time.Millisecond)
		wantUser(t, a.echo(withCookie("token", a.idp.sessionToken(subAdmin)), withCookie("impersonate", cookie)), adminUser.ID)
	})

	t.Run("should ignore impersonation cookie for non-admin users", func(t *testing.T) {
		a := newApp(t)
		plain := a.addUser(subUser)
		target := a.addUser(subOther)
		// Even a correctly signed cookie naming them as the "admin".
		cookie := impersonateToken(t, testJWTSecret, target.ID, plain.ID, a.clock.Now())
		opts := []reqOpt{withCookie("token", a.idp.sessionToken(subUser)), withCookie("impersonate", cookie)}
		wantUser(t, a.echo(opts...), plain.ID)
		if got := me(a, opts...); got["impersonating"] != false {
			t.Fatalf("/me = %v", got)
		}
	})

	t.Run("an admin who lost is_admin stops impersonating", func(t *testing.T) {
		a, adminUser, target, token := setup(t)
		cookie := impersonateToken(t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now())
		a.users.Update(adminUser.ID, func(u *ops.User) { u.IsAdmin = false })
		wantUser(t, a.echo(withCookie("token", token), withCookie("impersonate", cookie)), adminUser.ID)
	})

	// The TRAP in API.md E51: "impersonating" comes from the admin and the
	// cookie alone.
	t.Run("a target deactivated or deleted since: caller is the admin, impersonating stays true", func(t *testing.T) {
		for name, remove := range map[string]func(a *app, id int64){
			"deactivated": func(a *app, id int64) {
				now := a.clock.Now()
				a.users.Update(id, func(u *ops.User) { u.DeactivatedAt = &now })
			},
			"deleted": func(a *app, id int64) { a.users.Delete(id) },
		} {
			a, adminUser, target, token := setup(t)
			cookie := impersonateToken(t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now())
			remove(a, target.ID)
			opts := []reqOpt{withCookie("token", token), withCookie("impersonate", cookie)}
			body := a.echo(opts...)
			wantUser(t, body, adminUser.ID)
			if body["impersonated"] != false || body["is_admin"] != true {
				t.Fatalf("%s: caller = %v", name, body)
			}
			got := me(a, opts...)
			if got["impersonating"] != true || got["user"].(map[string]any)["id"] != float64(adminUser.ID) {
				t.Fatalf("%s: /me = %v", name, got)
			}
		}
	})

	t.Run("JWT_SECRET unset: every impersonation cookie is ignored", func(t *testing.T) {
		a := newApp(t, func(c *Config) { c.JWTSecret = "" })
		adminUser := a.addUser(subAdmin, admin)
		target := a.addUser(subUser)
		// What an attacker would send knowing the secret is empty.
		forged := fmt.Sprintf("%d:%d:%d:%x", target.ID, adminUser.ID, a.clock.Now().UnixMilli(),
			impersonationMAC("", fmt.Sprintf("%d:%d:%d", target.ID, adminUser.ID, a.clock.Now().UnixMilli())))
		wantUser(t, a.echo(withCookie("token", a.idp.sessionToken(subAdmin)), withCookie("impersonate", forged)), adminUser.ID)
	})

	t.Run("a bearer caller never impersonates, whatever cookies ride along", func(t *testing.T) {
		a, adminUser, target, _ := setup(t)
		cookie := impersonateToken(t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now())
		body := a.echo(withBearer(a.idp.bearerToken(subAdmin, "haruspex:read")), withCookie("impersonate", cookie))
		wantUser(t, body, adminUser.ID)
		if body["impersonated"] != false || body["bearer"] != true {
			t.Fatalf("caller = %v", body)
		}
		if got := me(a, withBearer(a.idp.bearerToken(subAdmin, "haruspex:read")), withCookie("impersonate", cookie)); got["impersonating"] != false {
			t.Fatalf("/me = %v", got)
		}
	})
}

func TestVerifyImpersonationToken(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	good := impersonateToken(t, "s3cret", 2, 1, now)

	if !regexp.MustCompile(`^2:1:1800000000000:[a-f0-9]{64}$`).MatchString(good) {
		t.Fatalf("token = %q", good)
	}
	// The format is fixed by cookies already in browsers at the cutover:
	// HMAC-SHA256 over "2:1:1800000000000" keyed by the secret, hex.
	if want := fmt.Sprintf("2:1:1800000000000:%x", impersonationMAC("s3cret", "2:1:1800000000000")); good != want {
		t.Fatalf("token = %q, want %q", good, want)
	}
	if got, ok := verifyImpersonation("s3cret", good, now); !ok || got.UserID != 2 || got.AdminID != 1 {
		t.Fatalf("verify = %+v, %v", got, ok)
	}
	// Upper-case hex decodes to the same bytes, as it did in Node.
	parts := strings.Split(good, ":")
	if _, ok := verifyImpersonation("s3cret", strings.Join(parts[:3], ":")+":"+strings.ToUpper(parts[3]), now); !ok {
		t.Fatal("upper-case hex signature refused")
	}
	// Only age is limited: a timestamp from the future passes (kept).
	if _, ok := verifyImpersonation("s3cret", impersonateToken(t, "s3cret", 2, 1, now.Add(time.Hour)), now); !ok {
		t.Fatal("future-dated token refused")
	}
	// Documented difference: parseInt read "2abc" as 2; here it is refused.
	junk := fmt.Sprintf("2abc:1:1800000000000:%x", impersonationMAC("s3cret", "2:1:1800000000000"))
	if _, ok := verifyImpersonation("s3cret", junk, now); ok {
		t.Fatal("a field with trailing junk was accepted")
	}
	if _, err := signImpersonation("", 2, 1, now); !errors.Is(err, errNoJWTSecret) {
		t.Fatalf("err = %v, want JWT_SECRET is not set", err)
	}
	if _, ok := verifyImpersonation("", good, now); ok {
		t.Fatal("verified without a secret")
	}
}

// Ported from lib/auth/impersonation.test.ts.
func TestStartImpersonation(t *testing.T) {
	start := func(a *app, userID any, opts ...reqOpt) *recorder {
		all := append([]reqOpt{sameOrigin(), withBody(fmt.Sprintf(`{"user_id":%v}`, userID))}, opts...)
		return a.do("POST", "/api/v1/impersonation", all...)
	}

	t.Run("should fail when not authenticated", func(t *testing.T) {
		a := newApp(t)
		rec := start(a, 2)
		wantError(t, rec, 401, ops.CodeUnauthorized, "Not authenticated")
		if len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatal("a cookie was set")
		}
	})

	t.Run("should fail when user is not admin", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		target := a.addUser(subOther)
		rec := start(a, target.ID, withCookie("token", a.idp.sessionToken(subUser)))
		wantError(t, rec, 403, ops.CodeUnauthorized, "Not authorized")
		if len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatal("a cookie was set")
		}
	})

	t.Run("should fail when target user does not exist", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subAdmin, admin)
		wantError(t, start(a, 999, withCookie("token", a.idp.sessionToken(subAdmin))), 404, ops.CodeNotFound, "User not found")
	})

	t.Run("should fail when trying to impersonate yourself", func(t *testing.T) {
		a := newApp(t)
		adminUser := a.addUser(subAdmin, admin)
		wantError(t, start(a, adminUser.ID, withCookie("token", a.idp.sessionToken(subAdmin))), 400, ops.CodeValidation, "Cannot impersonate yourself")
	})

	t.Run("should fail when trying to impersonate another admin", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subAdmin, admin)
		other := a.addUser(subOther, admin)
		wantError(t, start(a, other.ID, withCookie("token", a.idp.sessionToken(subAdmin))), 400, ops.CodeValidation, "Cannot impersonate another admin")
	})

	t.Run("should fail when trying to impersonate a deactivated user", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subAdmin, admin)
		gone := a.addUser(subOther, deactivated)
		wantError(t, start(a, gone.ID, withCookie("token", a.idp.sessionToken(subAdmin))), 400, ops.CodeValidation, "User is deactivated")
	})

	t.Run("a deactivated admin target is refused as an admin first", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subAdmin, admin)
		other := a.addUser(subOther, admin, deactivated)
		wantError(t, start(a, other.ID, withCookie("token", a.idp.sessionToken(subAdmin))), 400, ops.CodeValidation, "Cannot impersonate another admin")
	})

	t.Run("should succeed when admin impersonates another user", func(t *testing.T) {
		a := newApp(t)
		adminUser := a.addUser(subAdmin, admin)
		target := a.addUser(subUser)
		token := a.idp.sessionToken(subAdmin)
		rec := start(a, target.ID, withCookie("token", token))
		if rec.Code != 204 || rec.Body.Len() != 0 {
			t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
		}
		cookies := rec.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != "impersonate" {
			t.Fatalf("cookies = %v", cookies)
		}
		value := cookieValueOf(t, cookies[0])
		pattern := fmt.Sprintf(`^%d:%d:\d+:[a-f0-9]+$`, target.ID, adminUser.ID)
		if !regexp.MustCompile(pattern).MatchString(value) {
			t.Fatalf("cookie value %q does not match %s", value, pattern)
		}
		if want := cookieLine("impersonate", value, 3600, false); rec.Header().Get("Set-Cookie") != want {
			t.Fatalf("Set-Cookie = %q\nwant         %q", rec.Header().Get("Set-Cookie"), want)
		}
		// And the cookie it issued is one it accepts.
		wantUser(t, a.echo(withCookie("token", token), withCookie("impersonate", value)), target.ID)
	})

	t.Run("the cookie is Secure in production", func(t *testing.T) {
		a := newApp(t, func(c *Config) { c.NodeEnv = "production" })
		a.addUser(subAdmin, admin)
		target := a.addUser(subUser)
		rec := start(a, target.ID, withCookie("token", a.idp.sessionToken(subAdmin)))
		if !strings.Contains(rec.Header().Get("Set-Cookie"), "; HttpOnly; Secure; SameSite=Lax") {
			t.Fatalf("Set-Cookie = %q", rec.Header().Get("Set-Cookie"))
		}
	})

	t.Run("an admin already impersonating can switch targets directly", func(t *testing.T) {
		a := newApp(t)
		adminUser := a.addUser(subAdmin, admin)
		first := a.addUser(subUser)
		second := a.addUser(subOther)
		token := a.idp.sessionToken(subAdmin)
		current := impersonateToken(t, testJWTSecret, first.ID, adminUser.ID, a.clock.Now())
		rec := start(a, second.ID, withCookie("token", token), withCookie("impersonate", current))
		if rec.Code != 204 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		value := cookieValueOf(t, rec.Result().Cookies()[0])
		wantUser(t, a.echo(withCookie("token", token), withCookie("impersonate", value)), second.ID)
	})

	t.Run("JWT_SECRET unset: 500, no cookie", func(t *testing.T) {
		a := newApp(t, func(c *Config) { c.JWTSecret = "" })
		a.addUser(subAdmin, admin)
		target := a.addUser(subUser)
		rec := start(a, target.ID, withCookie("token", a.idp.sessionToken(subAdmin)))
		wantError(t, rec, 500, ops.CodeUnknown, "Something went wrong")
		if len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatal("a cookie was set")
		}
	})

	t.Run("a bearer token cannot start impersonation", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subAdmin, admin)
		target := a.addUser(subUser)
		rec := start(a, target.ID, withBearer(a.idp.bearerToken(subAdmin, "haruspex:read haruspex:write")))
		wantError(t, rec, 403, ops.CodeUnauthorized, "This needs a browser session")
		if len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatal("a cookie was set")
		}
	})

	t.Run("a cross-site request is refused before anything else", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subAdmin, admin)
		target := a.addUser(subUser)
		rec := a.do("POST", "/api/v1/impersonation",
			withCookie("token", a.idp.sessionToken(subAdmin)),
			withHeader("Content-Type", "application/json"), withHeader("Origin", "https://evil.example"),
			withBody(fmt.Sprintf(`{"user_id":%d}`, target.ID)))
		if rec.Code != 403 || len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatalf("status %d, cookies %v", rec.Code, rec.Header().Values("Set-Cookie"))
		}
	})

	t.Run("a body without a usable user_id is a 400", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subAdmin, admin)
		for _, body := range []string{`{}`, `{"user_id":null}`, `{"user_id":"2"}`, `{"user_id":1.5}`, `not json`, ``} {
			rec := a.do("POST", "/api/v1/impersonation", sameOrigin(), withBody(body),
				withCookie("token", a.idp.sessionToken(subAdmin)))
			if rec.Code != 400 {
				t.Errorf("body %q: status %d", body, rec.Code)
			}
		}
	})
}

func TestStopImpersonation(t *testing.T) {
	t.Run("should delete the impersonation cookie", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subAdmin, admin)
		rec := a.do("DELETE", "/api/v1/impersonation", sameOrigin(), withCookie("token", a.idp.sessionToken(subAdmin)))
		if rec.Code != 204 {
			t.Fatalf("status %d", rec.Code)
		}
		if got, want := rec.Header().Values("Set-Cookie"), []string{cookieLine("impersonate", "", 0, false)}; len(got) != 1 || got[0] != want[0] {
			t.Fatalf("Set-Cookie = %q, want %q", got, want)
		}
	})

	// Quirk 20: no authorization check of its own.
	t.Run("works for anyone, signed in or not", func(t *testing.T) {
		a := newApp(t)
		rec := a.do("DELETE", "/api/v1/impersonation", sameOrigin())
		if rec.Code != 204 || len(rec.Header().Values("Set-Cookie")) != 1 {
			t.Fatalf("status %d cookies %v", rec.Code, rec.Header().Values("Set-Cookie"))
		}
	})

	t.Run("a bearer token cannot stop impersonation", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		rec := a.do("DELETE", "/api/v1/impersonation", withHeader("Content-Type", "application/json"),
			withBearer(a.idp.bearerToken(subUser, "haruspex:write")))
		wantError(t, rec, 403, ops.CodeUnauthorized, "This needs a browser session")
	})
}

func TestMeLogoutConfig(t *testing.T) {
	t.Run("GET /me for an anonymous caller", func(t *testing.T) {
		a := newApp(t)
		rec := a.do("GET", "/api/v1/me")
		if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"user":null,"impersonating":false}` {
			t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "application/json" {
			t.Fatalf("Content-Type = %q", got)
		}
	})

	t.Run("GET /me returns the whole v_users row, nulls included, times in UTC", func(t *testing.T) {
		a := newApp(t)
		est := time.FixedZone("EST", -5*3600)
		u := a.addUser(subUser, func(u *ops.User) {
			u.Name, u.Email = "Pat Smith", "pat@example.com"
			u.CreatedAt = time.Date(2026, 1, 2, 3, 4, 5, 678000000, est)
			u.UpdatedAt = time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
		})
		rec := a.do("GET", "/api/v1/me", withCookie("token", a.idp.sessionToken(subUser)))
		want := fmt.Sprintf(`{"user":{"id":%d,"name":"Pat Smith","email":"pat@example.com","is_admin":false,`+
			`"deactivated_at":null,"idp_user_id":%q,"username":null,"picture_url":null,`+
			`"created_at":"2026-01-02T08:04:05.678Z","updated_at":"2026-02-03T04:05:06Z"},"impersonating":false}`, u.ID, subUser)
		if got := strings.TrimSpace(rec.Body.String()); got != want {
			t.Fatalf("body = %s\nwant   %s", got, want)
		}
	})

	t.Run("GET /me with a bad session is not an error", func(t *testing.T) {
		a := newApp(t)
		rec := a.do("GET", "/api/v1/me", withCookie("token", "garbage"))
		if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"user":null,"impersonating":false}` {
			t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("GET /me with a bearer token", func(t *testing.T) {
		a := newApp(t)
		u := a.addUser(subUser)
		body := decodeBody(t, a.do("GET", "/api/v1/me", withBearer(a.idp.bearerToken(subUser, "haruspex:read"))))
		if body["impersonating"] != false || body["user"].(map[string]any)["id"] != float64(u.ID) {
			t.Fatalf("/me = %v", body)
		}
	})

	// Trap T5 / quirk 6 was reproduced at first and fixed on 2026-12-01
	// (DECISIONS.md, 36): sign-out expires every session cookie, not only
	// token, and still never contacts identity.
	t.Run("POST /logout expires token, refresh_token, impersonate and refresh_backoff", func(t *testing.T) {
		a := newApp(t)
		adminUser := a.addUser(subAdmin, admin)
		target := a.addUser(subUser)
		rec := a.do("POST", "/api/v1/logout", sameOrigin(),
			withCookie("token", a.idp.sessionToken(subAdmin)),
			withCookie("refresh_token", a.idp.newRefreshToken(subAdmin)),
			withCookie("refresh_backoff", "1"),
			withCookie("impersonate", impersonateToken(t, testJWTSecret, target.ID, adminUser.ID, a.clock.Now())))
		if rec.Code != 204 || rec.Body.Len() != 0 {
			t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
		}
		// Each expiry carries the attributes the cookie was set with (Path=/,
		// no Domain), or the browser would keep the original.
		want := []string{
			"token=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
			"refresh_token=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
			"impersonate=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
			"refresh_backoff=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax",
		}
		if got := rec.Header().Values("Set-Cookie"); !slices.Equal(got, want) {
			t.Fatalf("Set-Cookie = %q\nwant %q", got, want)
		}
		if a.idp.refreshCount() != 0 || len(a.idp.requests()) != 0 {
			t.Fatal("sign-out contacted identity")
		}
	})

	t.Run("POST /logout is 204 for an anonymous caller, Secure in production", func(t *testing.T) {
		a := newApp(t, func(c *Config) { c.NodeEnv = "production" })
		rec := a.do("POST", "/api/v1/logout", sameOrigin())
		if rec.Code != 204 {
			t.Fatalf("status %d", rec.Code)
		}
		want := []string{
			"token=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax",
			"refresh_token=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax",
			"impersonate=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax",
			"refresh_backoff=; Path=/; Max-Age=0; HttpOnly; Secure; SameSite=Lax",
		}
		if got := rec.Header().Values("Set-Cookie"); !slices.Equal(got, want) {
			t.Fatalf("Set-Cookie = %q\nwant %q", got, want)
		}
	})

	t.Run("POST /logout needs a same-origin request", func(t *testing.T) {
		a := newApp(t)
		rec := a.do("POST", "/api/v1/logout", withHeader("Content-Type", "application/json"))
		if rec.Code != 403 || len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatalf("status %d cookies %v", rec.Code, rec.Header().Values("Set-Cookie"))
		}
	})

	t.Run("a bearer token cannot sign out", func(t *testing.T) {
		a := newApp(t)
		a.addUser(subUser)
		rec := a.do("POST", "/api/v1/logout", withHeader("Content-Type", "application/json"),
			withBearer(a.idp.bearerToken(subUser, "haruspex:write")))
		wantError(t, rec, 403, ops.CodeUnauthorized, "This needs a browser session")
		if len(rec.Header().Values("Set-Cookie")) != 0 {
			t.Fatal("a cookie was changed")
		}
	})

	t.Run("GET /config", func(t *testing.T) {
		cases := []struct {
			name string
			mod  func(*Config)
			want string
		}{
			{"as deployed", func(*Config) {},
				`{"environment":"staging","idp_public_url":"https://identity.test","mcp_url":"https://haruspex.test/mcp"}`},
			{"MCP_RESOURCE_URL trimmed", func(c *Config) { c.MCPResourceURL = "  https://x.test/mcp \n" },
				`{"environment":"staging","idp_public_url":"https://identity.test","mcp_url":"https://x.test/mcp"}`},
			{"no MCP resource: this site's /mcp, trailing slashes dropped", func(c *Config) { c.MCPResourceURL = ""; c.AppBaseURL = "https://haruspex.test//" },
				`{"environment":"staging","idp_public_url":"https://identity.test","mcp_url":"https://haruspex.test/mcp"}`},
			{"nothing configured", func(c *Config) { c.MCPResourceURL = " "; c.AppBaseURL = ""; c.IDPPublicURL = ""; c.Env = "" },
				`{"environment":"local","idp_public_url":null,"mcp_url":null}`},
		}
		for _, tc := range cases {
			a := newApp(t, tc.mod)
			rec := a.do("GET", "/api/v1/config")
			if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != tc.want {
				t.Errorf("%s: status %d body %s\nwant %s", tc.name, rec.Code, rec.Body.String(), tc.want)
			}
		}
	})

	t.Run("GET /config never carries a secret", func(t *testing.T) {
		a := newApp(t)
		body := a.do("GET", "/api/v1/config").Body.String()
		for _, secret := range []string{testClientSecret, testJWTSecret, testClientID} {
			if strings.Contains(body, secret) {
				t.Fatalf("config leaks %q: %s", secret, body)
			}
		}
	})
}
