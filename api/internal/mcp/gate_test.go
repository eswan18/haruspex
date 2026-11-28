package mcp

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/auth"
)

// The gate in front of /mcp, case by case, with the exact status, headers
// and body of each answer (integrations.md section 2.3; lib/mcp/auth.test.ts
// and app/mcp/route.test.ts).

const (
	signInChallenge  = `Bearer resource_metadata="` + testMetadataURL + `", scope="haruspex:read haruspex:write"`
	signInBody       = `{"error_description":"Sign in required"}`
	invalidChallenge = `Bearer error="invalid_token", error_description="Token not accepted", scope="haruspex:read haruspex:write", resource_metadata="` + testMetadataURL + `"`
	invalidBody      = `{"error":"invalid_token","error_description":"Token not accepted"}`
	floorChallenge   = `Bearer error="insufficient_scope", error_description="This needs haruspex:read or haruspex:write", scope="haruspex:read", resource_metadata="` + testMetadataURL + `"`
	floorBody        = `{"error":"insufficient_scope","error_description":"This needs haruspex:read or haruspex:write"}`
	identityDownBody = `{"error":"temporarily_unavailable","error_description":"The sign-in service (identity) is unreachable. Retry shortly."}`
	notConfiguredMsg = `{"error":"unavailable","error_description":"MCP is not configured here"}`
	scopeChallengeW  = `Bearer error="insufficient_scope", error_description="Insufficient scope", scope="haruspex:write", resource_metadata="` + testMetadataURL + `"`
	scopeChallengeR  = `Bearer error="insufficient_scope", error_description="Insufficient scope", scope="haruspex:read", resource_metadata="` + testMetadataURL + `"`
	scopeBody        = `{"error":"insufficient_scope","error_description":"Insufficient scope"}`
	methodNotAllowed = `{"jsonrpc":"2.0","error":{"code":-32000,"message":"Method not allowed."},"id":null}`
)

const toolsList = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

func TestGateRefusesWhenNotConfigured(t *testing.T) {
	for _, unset := range []string{"MCP_RESOURCE_URL", "IDP_PUBLIC_URL"} {
		t.Run(unset+" unset: 503, before even looking for a token", func(t *testing.T) {
			w := newWorld(t, worldOpts{clear: []string{unset}})
			wantResponse(t, w.do("POST", "/mcp", "", toolsList, legacyHeaders...), 503, notConfiguredMsg,
				"Content-Type", "application/json", "WWW-Authenticate", "", "Retry-After", "")
			wantResponse(t, w.do("POST", "/mcp", "Bearer anything", toolsList, legacyHeaders...), 503, notConfiguredMsg)
		})
	}
}

func TestGateWithoutAToken(t *testing.T) {
	w := newWorld(t, worldOpts{})
	t.Run("answers POST with 401 and the sign-in challenge", func(t *testing.T) {
		wantResponse(t, w.do("POST", "/mcp", "", toolsList, "Content-Type", "application/json"), 401, signInBody,
			"WWW-Authenticate", signInChallenge, "Content-Type", "application/json")
	})
	t.Run("answers GET and DELETE with 401 too", func(t *testing.T) {
		for _, method := range []string{"GET", "DELETE"} {
			wantResponse(t, w.do(method, "/mcp", "", ""), 401, signInBody, "WWW-Authenticate", signInChallenge)
		}
	})
	t.Run("HEAD is GET, so 401 as well", func(t *testing.T) {
		rec := w.do("HEAD", "/mcp", "", "")
		if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") != signInChallenge {
			t.Errorf("HEAD: %d %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	})
	t.Run("treats a non-Bearer Authorization header as no token", func(t *testing.T) {
		for _, header := range []string{"Basic dXNlcjpwYXNz", "Bearer", "Bearer ", "Bearer two tokens", "Token abc"} {
			wantResponse(t, w.do("POST", "/mcp", header, toolsList, legacyHeaders...), 401, signInBody, "WWW-Authenticate", signInChallenge)
		}
	})
	t.Run("the scheme is case-insensitive and trailing space is allowed", func(t *testing.T) {
		users := auth.NewMemoryUserStore()
		users.Add(user("case-sub", false))
		w := newWorld(t, worldOpts{users: users})
		rec := w.do("POST", "/mcp", "bEaReR "+w.identity.token(t, "case-sub", "haruspex:read")+"  ", toolsList, legacyHeaders...)
		if rec.Code != 200 {
			t.Errorf("status %d: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestGateRefusesABadToken(t *testing.T) {
	users := auth.NewMemoryUserStore()
	users.Add(user("idp-user-1", false))
	w := newWorld(t, worldOpts{users: users})
	cases := map[string]string{
		"a token for another resource":      w.identity.token(t, "idp-user-1", bothScopes, func(_, c map[string]any) { c["aud"] = "https://sensibility.money/mcp" }),
		"a token from another issuer":       w.identity.token(t, "idp-user-1", bothScopes, func(_, c map[string]any) { c["iss"] = "https://identity.ethanswan.com" }),
		"a token with no typ (an ID token)": w.identity.token(t, "idp-user-1", bothScopes, func(h, _ map[string]any) { delete(h, "typ") }),
		"typ JWT":                           w.identity.token(t, "idp-user-1", bothScopes, func(h, _ map[string]any) { h["typ"] = "JWT" }),
		"an expired token":                  w.identity.token(t, "idp-user-1", bothScopes, func(_, c map[string]any) { c["exp"] = time.Now().Unix() - 1 }),
		"a token with no client_id":         w.identity.token(t, "idp-user-1", bothScopes, func(_, c map[string]any) { delete(c, "client_id") }),
		"a token with no exp":               w.identity.token(t, "idp-user-1", bothScopes, func(_, c map[string]any) { delete(c, "exp") }),
		"a token with no sub":               w.identity.token(t, "idp-user-1", bothScopes, func(_, c map[string]any) { delete(c, "sub") }),
		"no key matches the kid":            w.identity.token(t, "idp-user-1", bothScopes, func(h, _ map[string]any) { h["kid"] = "key-2" }),
		"something that is not a JWT":       "not-a-jwt",
		"a token signed by another key": func() string {
			h, c := claimsFor("idp-user-1", bothScopes)
			return signES256(t, newKey(t), h, c)
		}(),
		"an HS256-signed token": func() string {
			h, c := claimsFor("idp-user-1", bothScopes)
			h["alg"] = "HS256"
			return signHS256(t, []byte("secret"), h, c)
		}(),
	}
	for name, token := range cases {
		t.Run(name+": 401 invalid_token, without echoing it", func(t *testing.T) {
			rec := w.do("POST", "/mcp", "Bearer "+token, toolsList, legacyHeaders...)
			wantResponse(t, rec, 401, invalidBody, "WWW-Authenticate", invalidChallenge, "Content-Type", "application/json")
			if strings.Contains(rec.Header().Get("WWW-Authenticate"), token) || strings.Contains(rec.Body.String(), token) {
				t.Error("the token was echoed")
			}
		})
	}
	t.Run("accepts typ application/at+jwt in any case", func(t *testing.T) {
		token := w.identity.token(t, "idp-user-1", bothScopes, func(h, _ map[string]any) { h["typ"] = "Application/AT+JWT" })
		if rec := w.do("POST", "/mcp", "Bearer "+token, toolsList, legacyHeaders...); rec.Code != 200 {
			t.Errorf("status %d: %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("accepts aud as a string equal to the resource", func(t *testing.T) {
		token := w.identity.token(t, "idp-user-1", bothScopes, func(_, c map[string]any) { c["aud"] = testResource })
		if rec := w.do("POST", "/mcp", "Bearer "+token, toolsList, legacyHeaders...); rec.Code != 200 {
			t.Errorf("status %d: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestGateWhenIdentityKeysCannotBeFetched(t *testing.T) {
	for name, setup := range map[string]func(*identity){
		"a non-2xx response": func(id *identity) {
			id.fail(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
		},
		"identity is down": func(id *identity) { id.srv.Close() },
		"a malformed key set": func(id *identity) {
			id.fail(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"keys": "not a list"`))
			})
		},
	} {
		t.Run(name+": 503 with Retry-After, never 401", func(t *testing.T) {
			users := auth.NewMemoryUserStore()
			users.Add(user("idp-user-1", false))
			w := newWorld(t, worldOpts{users: users})
			token := w.identity.token(t, "idp-user-1", bothScopes)
			setup(w.identity)
			rec := w.do("POST", "/mcp", "Bearer "+token, toolsList, legacyHeaders...)
			wantResponse(t, rec, 503, identityDownBody, "Retry-After", "30", "WWW-Authenticate", "", "Content-Type", "application/json")
		})
	}
}

func TestGateScopeFloorAndUsers(t *testing.T) {
	users := auth.NewMemoryUserStore()
	users.Add(user("member-sub", false))
	gone := user("gone-sub", false)
	now := time.Now()
	gone.DeactivatedAt = &now
	users.Add(gone)
	w := newWorld(t, worldOpts{users: users})

	t.Run("refuses with 403 insufficient_scope when the token has neither scope", func(t *testing.T) {
		wantResponse(t, w.do("POST", "/mcp", "Bearer "+w.identity.token(t, "member-sub", "openid profile"), toolsList, legacyHeaders...),
			403, floorBody, "WWW-Authenticate", floorChallenge)
	})
	t.Run("a token with no scope claim at all is the same", func(t *testing.T) {
		token := w.identity.token(t, "member-sub", "", func(_, c map[string]any) { delete(c, "scope") })
		wantResponse(t, w.do("POST", "/mcp", "Bearer "+token, toolsList, legacyHeaders...), 403, floorBody, "WWW-Authenticate", floorChallenge)
	})
	t.Run("the scope floor comes before the user lookup", func(t *testing.T) {
		wantResponse(t, w.do("POST", "/mcp", "Bearer "+w.identity.token(t, "nobody-sub", "openid"), toolsList, legacyHeaders...),
			403, floorBody, "WWW-Authenticate", floorChallenge)
	})
	t.Run("refuses an unknown sub with 403 and says where to sign in", func(t *testing.T) {
		wantResponse(t, w.do("POST", "/mcp", "Bearer "+w.identity.token(t, "nobody-sub", bothScopes), toolsList, legacyHeaders...),
			403, `{"error":"access_denied","error_description":"No haruspex account for this sign-in yet. Sign in at https://haruspex.test once, then reconnect."}`,
			"WWW-Authenticate", "", "Content-Type", "application/json")
	})
	t.Run("refuses a deactivated user with 403", func(t *testing.T) {
		wantResponse(t, w.do("POST", "/mcp", "Bearer "+w.identity.token(t, "gone-sub", bothScopes), toolsList, legacyHeaders...),
			403, `{"error":"access_denied","error_description":"This haruspex account is deactivated."}`, "WWW-Authenticate", "")
	})
	t.Run("a member with a read token is let through", func(t *testing.T) {
		rec := w.do("POST", "/mcp", "Bearer "+w.identity.token(t, "member-sub", "haruspex:read"), toolsList, legacyHeaders...)
		if rec.Code != 200 {
			t.Errorf("status %d: %s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Mcp-Session-Id") != "" {
			t.Error("a session id was issued; the server is stateless")
		}
	})
}

func TestGateFallsBackToTheRequestOriginWithoutAppBaseURL(t *testing.T) {
	w := newWorld(t, worldOpts{clear: []string{"APP_BASE_URL"}})
	rec := w.do("POST", "/mcp", "Bearer "+w.identity.token(t, "nobody-sub", bothScopes), toolsList, legacyHeaders...)
	// httptest.NewRequest is http://example.com.
	wantResponse(t, rec, 403, `{"error":"access_denied","error_description":"No haruspex account for this sign-in yet. Sign in at http://example.com once, then reconnect."}`)
}

func TestGateUserLookupFailureIsABare500(t *testing.T) {
	users := auth.NewMemoryUserStore()
	users.FindErr = errors.New("connection refused")
	w := newWorld(t, worldOpts{users: users})
	wantResponse(t, w.do("POST", "/mcp", "Bearer "+w.identity.token(t, "any-sub", bothScopes), toolsList, legacyHeaders...), 500, "")
}

// Methods, as the old route answered them: OPTIONS without the gate, the
// three exported methods (and HEAD) through it, anything else a bare 405.
func TestMethods(t *testing.T) {
	users := auth.NewMemoryUserStore()
	users.Add(user("member-sub", false))
	w := newWorld(t, worldOpts{users: users})
	token := "Bearer " + w.identity.token(t, "member-sub", bothScopes)

	t.Run("OPTIONS: 204 with Allow, no token needed", func(t *testing.T) {
		wantResponse(t, w.do("OPTIONS", "/mcp", "", ""), 204, "", "Allow", "DELETE, GET, HEAD, OPTIONS, POST", "WWW-Authenticate", "")
	})
	t.Run("PUT and PATCH: a bare 405, even without a token", func(t *testing.T) {
		for _, method := range []string{"PUT", "PATCH"} {
			wantResponse(t, w.do(method, "/mcp", "", ""), 405, "", "Allow", "", "Content-Type", "")
			wantResponse(t, w.do(method, "/mcp", token, ""), 405, "", "Allow", "")
		}
	})
	t.Run("GET and DELETE with a token: stateless, so 405 Method not allowed", func(t *testing.T) {
		for _, method := range []string{"GET", "DELETE"} {
			wantResponse(t, w.do(method, "/mcp", token, "", "Accept", "text/event-stream", "MCP-Protocol-Version", "2025-11-25"),
				405, methodNotAllowed, "Allow", "POST", "Content-Type", "application/json")
		}
	})
	t.Run("a body over 4 MiB is 413, as the old SDK's bound was", func(t *testing.T) {
		big := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_prop","arguments":{"pad":"` + strings.Repeat("x", 4<<20) + `"}}}`
		if rec := w.do("POST", "/mcp", token, big, legacyHeaders...); rec.Code != 413 {
			t.Errorf("status %d: %.200s", rec.Code, rec.Body.String())
		}
	})
	t.Run("HEAD with a token: the same, without a body", func(t *testing.T) {
		rec := w.do("HEAD", "/mcp", token, "")
		if rec.Code != 405 || rec.Header().Get("Allow") != "POST" {
			t.Errorf("HEAD: %d Allow %q", rec.Code, rec.Header().Get("Allow"))
		}
	})
}

// The per-tool scope challenge: HTTP 403 before the tool runs, naming the
// tool's scope, both ways round; tools/list is never challenged.
func TestPerToolScopeChallenge(t *testing.T) {
	users := auth.NewMemoryUserStore()
	users.Add(user("member-sub", false))
	users.Add(user("admin-sub", true))
	f := &fakeOps{}
	w := newWorld(t, worldOpts{users: users, ops: f, suggestions: emptySuggestions})
	readOnly := w.identity.token(t, "member-sub", "haruspex:read")
	writeOnly := w.identity.token(t, "member-sub", "haruspex:write")

	t.Run("refuses create_prop from a read-only caller with HTTP 403", func(t *testing.T) {
		rec := w.rpc(readOnly, "tools/call", map[string]any{"name": "create_prop", "arguments": map[string]any{"text": "Will it rain?", "personal": true}})
		wantResponse(t, rec, 403, scopeBody, "WWW-Authenticate", scopeChallengeW, "Content-Type", "application/json")
	})
	t.Run("refuses resolve_prop from a read-only caller with HTTP 403", func(t *testing.T) {
		rec := w.rpc(readOnly, "tools/call", map[string]any{"name": "resolve_prop", "arguments": map[string]any{"prop_id": 1, "resolution": true}})
		wantResponse(t, rec, 403, scopeBody, "WWW-Authenticate", scopeChallengeW)
	})
	t.Run("refuses a read from a write-only caller with HTTP 403 for haruspex:read", func(t *testing.T) {
		rec := w.rpc(writeOnly, "tools/call", map[string]any{"name": "list_categories", "arguments": map[string]any{}})
		wantResponse(t, rec, 403, scopeBody, "WWW-Authenticate", scopeChallengeR)
	})
	t.Run("the challenge comes before argument validation", func(t *testing.T) {
		rec := w.rpc(readOnly, "tools/call", map[string]any{"name": "create_prop", "arguments": map[string]any{}})
		wantResponse(t, rec, 403, scopeBody, "WWW-Authenticate", scopeChallengeW)
	})
	t.Run("a batch is challenged on any of its calls", func(t *testing.T) {
		body := `[{"jsonrpc":"2.0","id":1,"method":"tools/list"},{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_prop","arguments":{}}}]`
		rec := w.do("POST", "/mcp", "Bearer "+readOnly, body, "Content-Type", "application/json", "Accept", "application/json, text/event-stream", "MCP-Protocol-Version", "2025-03-26")
		wantResponse(t, rec, 403, scopeBody, "WWW-Authenticate", scopeChallengeW)
	})
	t.Run("tools/list is not challenged: a read-only token still lists the write tools", func(t *testing.T) {
		names := toolNames(t, sseData(t, w.rpc(readOnly, "tools/list", nil)))
		if strings.Join(names, ",") != "list_competitions,list_categories,list_props,get_prop,create_prop,resolve_prop" {
			t.Errorf("tools = %v", names)
		}
	})
	t.Run("a tool the caller is not offered is unknown, not challenged", func(t *testing.T) {
		msg := sseData(t, w.rpc(writeOnly, "tools/call", map[string]any{"name": "list_suggested_props", "arguments": map[string]any{}}))
		wantRPCError(t, msg, -32602, "Tool list_suggested_props not found")
	})
	t.Run("a site admin's read-only token reaches the admin tool", func(t *testing.T) {
		admin := w.identity.token(t, "admin-sub", "haruspex:read")
		msg := sseData(t, w.rpc(admin, "tools/call", map[string]any{"name": "list_suggested_props", "arguments": map[string]any{}}))
		if _, ok := msg["result"]; !ok {
			t.Errorf("reply %v", msg)
		}
		adminWriteOnly := w.identity.token(t, "admin-sub", "haruspex:write")
		wantResponse(t, w.rpc(adminWriteOnly, "tools/call", map[string]any{"name": "list_suggested_props", "arguments": map[string]any{}}),
			403, scopeBody, "WWW-Authenticate", scopeChallengeR)
	})
	if calls := f.called(); len(calls) != 0 {
		t.Errorf("a refused call reached ops: %v", calls)
	}
}

func toolNames(t *testing.T, msg map[string]any) []string {
	t.Helper()
	result, _ := msg["result"].(map[string]any)
	list, _ := result["tools"].([]any)
	var names []string
	for _, tool := range list {
		names = append(names, tool.(map[string]any)["name"].(string))
	}
	return names
}

func wantRPCError(t *testing.T, msg map[string]any, code float64, message string) {
	t.Helper()
	e, _ := msg["error"].(map[string]any)
	if e == nil || e["code"] != code || e["message"] != message {
		t.Errorf("error = %v, want %v %q", msg["error"], code, message)
	}
}
