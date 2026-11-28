package api_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/api"
	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/config"
	"github.com/eswan18/haruspex/api/internal/httpx"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The handlers' own scope check, with the caller injected: what a bearer
// caller gets if the mux is ever served without the authentication
// middleware in front of it.
func TestBearerScopeBackstop(t *testing.T) {
	h := newHarness(t)
	d := h.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	const createBody = `{"name":"Bearer made","is_private":true,"forecasts_open_date":null,"forecasts_close_date":null,"end_date":null}`

	t.Run("a GET needs haruspex:read", func(t *testing.T) {
		wantError(t, h.do(opstest.BearerCaller(admin, ops.ScopeWrite), "GET", "/competitions", ""), 403, "UNAUTHORIZED", "Insufficient scope")
		array(t, h.do(opstest.BearerCaller(admin, ops.ScopeRead), "GET", "/competitions", ""))
	})
	t.Run("every other method needs haruspex:write", func(t *testing.T) {
		readOnly := opstest.BearerCaller(admin, ops.ScopeRead)
		wantError(t, h.do(readOnly, "POST", "/competitions", createBody), 403, "UNAUTHORIZED", "Insufficient scope")
		wantError(t, h.do(readOnly, "PATCH", "/competitions/"+id(private.ID), `{"name":"x"}`), 403, "UNAUTHORIZED", "Insufficient scope")
		wantError(t, h.do(readOnly, "DELETE", "/competitions/"+id(private.ID), ""), 403, "UNAUTHORIZED", "Insufficient scope")
		if _, _, _, _, _, found := h.competitionRow(t, "name = $1", "Bearer made"); found {
			t.Error("a read-only token created a competition")
		}
		wantNoContent(t, h.do(opstest.BearerCaller(admin, ops.ScopeWrite), "POST", "/competitions", createBody))
	})
	t.Run("a session caller is not limited by scopes", func(t *testing.T) {
		wantNoContent(t, h.do(session(admin), "PATCH", "/competitions/"+id(private.ID), `{"name":"Renamed by a session"}`))
	})
	t.Run("E1 gives a bearer caller the member view, a session the rls view", func(t *testing.T) {
		asBearer := array(t, h.do(opstest.BearerCaller(admin, ops.ScopeRead), "GET", "/competitions", ""))
		asSession := array(t, h.do(session(admin), "GET", "/competitions", ""))
		if find(asBearer, "id", private.ID) != nil {
			t.Error("a bearer site admin was shown a private competition they are not in")
		}
		if find(asSession, "id", private.ID) == nil {
			t.Error("a session site admin was not shown it")
		}
	})
	// CHANGED ON PURPOSE: this was "E3 has no view: the same bearer caller
	// reads it by id" and expected 200. E3 now reads in the member view, so
	// the bearer site admin gets the 404 of a missing id; the session is
	// unchanged.
	t.Run("E3 reads in the member view too: 404 for the bearer caller, 200 for the session", func(t *testing.T) {
		wantError(t, h.do(opstest.BearerCaller(admin, ops.ScopeRead), "GET", "/competitions/"+id(private.ID), ""), 404, "NOT_FOUND", "Competition not found")
		object(t, h.do(session(admin), "GET", "/competitions/"+id(private.ID), ""))
	})
}

// The same through the real stack: the cross-site check and auth's
// middleware in front of the handlers, with tokens signed by a stand-in for
// identity. This is where the gate's own response shapes are checked
// (API.md section 1.3).
const (
	gateIssuer   = "https://identity.test"
	gateResource = "https://haruspex.test/mcp"
	gateKeyID    = "key-1"
)

type gate struct {
	t       *testing.T
	key     *ecdsa.PrivateKey
	handler http.Handler
	env     *opstest.Env
}

func newGate(t *testing.T) *gate {
	t.Helper()
	env := opstest.New(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/jwks.json" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "EC", "crv": "P-256", "kid": gateKeyID, "use": "sig", "alg": "ES256",
			"x": b64(key.X.FillBytes(make([]byte, 32))), "y": b64(key.Y.FillBytes(make([]byte, 32))),
		}}})
	}))
	t.Cleanup(identity.Close)

	cfg := config.Config{
		IDPBaseURL: identity.URL, IDPPublicURL: gateIssuer, IDPAudience: "ethanswan:haruspex",
		MCPResourceURL: gateResource, AppBaseURL: opstest.BaseURL, JWTSecret: opstest.JWTSecret,
	}
	authSvc := auth.New(auth.Options{Config: cfg, Users: auth.NewPGUserStore(env.DB.App), HTTPClient: identity.Client()})
	t.Cleanup(authSvc.Wait)

	mux := http.NewServeMux()
	api.Register(mux, env.Svc)
	crossSite := httpx.CrossSite{AllowedOrigin: cfg.AppBaseURL, Exempt: auth.HasAuthorization}
	return &gate{t: t, key: key, env: env, handler: crossSite.Middleware(authSvc.Middleware(mux))}
}

// token mints an access token for the user's identity subject as identity
// does: ES256, typ at+jwt, the MCP resource as audience.
func (g *gate) token(u testdb.User, scope string) string {
	g.t.Helper()
	now := time.Now().Unix()
	part := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			g.t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	input := part(map[string]any{"alg": "ES256", "typ": "at+jwt", "kid": gateKeyID}) + "." + part(map[string]any{
		"iss": gateIssuer, "aud": []string{gateResource}, "sub": u.IDPUserID, "client_id": "client-1",
		"scope": scope, "exp": now + 3600, "iat": now, "jti": "jti-" + u.IDPUserID + scope,
	})
	digest := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, g.key, digest[:])
	if err != nil {
		g.t.Fatal(err)
	}
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (g *gate) do(method, path, authorization, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	g.handler.ServeHTTP(rec, req)
	return rec
}

func TestBearerThroughTheRealGate(t *testing.T) {
	g := newGate(t)
	d := g.env.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	const createBody = `{"name":"Gate made","is_private":true,"forecasts_open_date":null,"forecasts_close_date":null,"end_date":null}`
	created := func() bool {
		var n int
		_ = d.Owner.QueryRow(ctx, `SELECT count(*) FROM competitions WHERE name = 'Gate made'`).Scan(&n)
		return n > 0
	}

	t.Run("a read token reads, in the member view", func(t *testing.T) {
		rec := g.do("GET", "/competitions", "Bearer "+g.token(admin, "haruspex:read"), "")
		list := array(t, rec)
		if find(list, "id", private.ID) != nil {
			t.Error("the member view showed a site admin a private competition they are not in")
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
	})

	t.Run("a read token cannot write: 403 Insufficient scope, with the challenge", func(t *testing.T) {
		rec := g.do("POST", "/competitions", "Bearer "+g.token(admin, "haruspex:read"), createBody)
		wantError(t, rec, 403, "UNAUTHORIZED", "Insufficient scope")
		challenge := rec.Header().Get("WWW-Authenticate")
		if !strings.Contains(challenge, `error="insufficient_scope"`) || !strings.Contains(challenge, `scope="haruspex:write"`) {
			t.Errorf("WWW-Authenticate = %q", challenge)
		}
		if created() {
			t.Error("the competition was created anyway")
		}
	})

	t.Run("a write-only token cannot read", func(t *testing.T) {
		rec := g.do("GET", "/competitions", "Bearer "+g.token(admin, "haruspex:write"), "")
		wantError(t, rec, 403, "UNAUTHORIZED", "Insufficient scope")
		if !strings.Contains(rec.Header().Get("WWW-Authenticate"), `scope="haruspex:read"`) {
			t.Errorf("WWW-Authenticate = %q", rec.Header().Get("WWW-Authenticate"))
		}
	})

	t.Run("a token with neither scope", func(t *testing.T) {
		wantError(t, g.do("GET", "/competitions", "Bearer "+g.token(admin, "openid profile"), ""),
			403, "UNAUTHORIZED", "This needs haruspex:read or haruspex:write")
	})

	t.Run("a token that does not verify is refused, never downgraded to anonymous", func(t *testing.T) {
		// Anonymous would get 200 here; a bad token must not.
		rec := g.do("GET", "/competitions", "Bearer not.a.token", "")
		wantError(t, rec, 401, "UNAUTHORIZED", "Token not accepted")
		if rec.Header().Get("WWW-Authenticate") == "" {
			t.Error("no WWW-Authenticate on the 401")
		}
	})

	t.Run("an Authorization header that is not Bearer", func(t *testing.T) {
		wantError(t, g.do("GET", "/competitions", "Basic dXNlcjpwYXNz", ""), 401, "UNAUTHORIZED", "Sign in required")
	})

	t.Run("a write token writes, with no Origin header", func(t *testing.T) {
		wantNoContent(t, g.do("POST", "/competitions", "Bearer "+g.token(admin, "haruspex:read haruspex:write"), createBody))
		if !created() {
			t.Error("the competition was not created")
		}
	})

	t.Run("a deactivated user's token", func(t *testing.T) {
		gone := d.CreateDeactivatedUser(t, testdb.UserOpts{})
		wantError(t, g.do("GET", "/competitions", "Bearer "+g.token(gone, "haruspex:read"), ""),
			403, "UNAUTHORIZED", "This haruspex account is deactivated.")
	})

	t.Run("no Authorization and no cookie is anonymous: served where anyone may call, 401 where not", func(t *testing.T) {
		array(t, g.do("GET", "/competitions", "", ""))
		wantError(t, g.do("GET", "/categories", "", ""), 401, "UNAUTHORIZED", "You must be logged in to view categories")
		wantError(t, g.do("GET", "/competitions/writable", "", ""), 401, "UNAUTHORIZED", "You must be logged in")
	})

	t.Run("an anonymous write is stopped by the cross-site check before the handler", func(t *testing.T) {
		wantError(t, g.do("POST", "/competitions", "", createBody), 403, "UNAUTHORIZED", "Cross-site request refused")
	})
}

// The member view on the competition and member endpoints, through the real
// gate: a site admin's token against a private competition they are not in
// (P), one they are in (Q), and an id that does not exist. P must be
// byte-for-byte the missing id.
func TestBearerMemberViewOfCompetitionsThroughTheRealGate(t *testing.T) {
	g := newGate(t)
	d := g.env.DB
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	owner := d.CreateUser(t, testdb.UserOpts{})
	p := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, p.ID, owner.ID, testdb.RoleAdmin)
	q := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	d.AddMember(t, q.ID, admin.ID, testdb.RoleForecaster)
	const missing = "2147483000"
	read := "Bearer " + g.token(admin, "haruspex:read")
	write := "Bearer " + g.token(admin, "haruspex:read haruspex:write")
	// sameAsMissing fails unless the request answers for P exactly as for an
	// id that does not exist, and returns that answer.
	sameAsMissing := func(t *testing.T, method, suffix, authorization, body string) *httptest.ResponseRecorder {
		t.Helper()
		hidden := g.do(method, "/competitions/"+id(p.ID)+suffix, authorization, body)
		gone := g.do(method, "/competitions/"+missing+suffix, authorization, body)
		if hidden.Code != gone.Code || hidden.Body.String() != gone.Body.String() {
			t.Errorf("%s …%s: P answers %d %s, a missing id %d %s", method, suffix, hidden.Code, hidden.Body, gone.Code, gone.Body)
		}
		return hidden
	}

	t.Run("GET /competitions/{id}: 404 for P as for a missing id, 200 for Q", func(t *testing.T) {
		wantError(t, sameAsMissing(t, "GET", "", read, ""), 404, "NOT_FOUND", "Competition not found")
		got := object(t, g.do("GET", "/competitions/"+id(q.ID), read, ""))
		if int64(got["id"].(float64)) != q.ID {
			t.Errorf("got %v", got)
		}
	})
	t.Run("the roster, the count, the role: empty for P as for a missing id", func(t *testing.T) {
		if list := array(t, sameAsMissing(t, "GET", "/members", read, "")); len(list) != 0 {
			t.Errorf("roster of P = %v", list)
		}
		if got := object(t, sameAsMissing(t, "GET", "/member-count", read, "")); got["count"] != float64(0) {
			t.Errorf("member count of P = %v", got)
		}
		if got := object(t, sameAsMissing(t, "GET", "/role", read, "")); got["role"] != nil {
			t.Errorf("role in P = %v", got)
		}
		sameAsMissing(t, "GET", "/eligible-members", read, "")
		// Q's roster comes, with the addresses a site admin is shown.
		list := array(t, g.do("GET", "/competitions/"+id(q.ID)+"/members", read, ""))
		if len(list) != 1 || list[0]["user_email"] != admin.Email {
			t.Errorf("roster of Q = %v", list)
		}
	})
	t.Run("writes on P answer as on a missing id and change nothing", func(t *testing.T) {
		wantError(t, sameAsMissing(t, "PATCH", "", write, `{"name":"Renamed through the gate"}`), 404, "NOT_FOUND", "Competition not found")
		wantError(t, sameAsMissing(t, "DELETE", "", write, ""), 404, "NOT_FOUND", "Competition not found")
		wantError(t, sameAsMissing(t, "POST", "/members", write, `{"user_id":`+id(admin.ID)+`,"role":"admin"}`), 500, "DATABASE_ERROR", "Failed to add member")
		wantError(t, sameAsMissing(t, "DELETE", "/members/"+id(owner.ID), write, ""), 403, "UNAUTHORIZED", "Only competition admins can remove members")
		wantError(t, sameAsMissing(t, "PATCH", "/members/"+id(owner.ID), write, `{"role":"forecaster"}`), 403, "UNAUTHORIZED", "Only competition admins can update roles")
		var name string
		var members int
		if err := d.Owner.QueryRow(ctx, `SELECT c.name, (SELECT count(*) FROM competition_members m WHERE m.competition_id = c.id AND m.role = 'admin')
			FROM competitions c WHERE c.id = $1`, p.ID).Scan(&name, &members); err != nil {
			t.Fatal(err)
		}
		if name != p.Name || members != 1 {
			t.Errorf("P is now %q with %d admins", name, members)
		}
	})
	t.Run("the owner's own token reads P", func(t *testing.T) {
		object(t, g.do("GET", "/competitions/"+id(p.ID), "Bearer "+g.token(owner, "haruspex:read"), ""))
		if list := array(t, g.do("GET", "/competitions/"+id(p.ID)+"/members", "Bearer "+g.token(owner, "haruspex:read"), "")); len(list) != 1 {
			t.Errorf("roster = %v", list)
		}
	})
}
