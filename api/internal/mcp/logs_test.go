package mcp

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// A token never reaches a log line, a response body or a response header,
// whatever the gate or a tool decides.
func TestTokensNeverAppearInLogsOrErrors(t *testing.T) {
	logs := captureDefaultLog(t) // auth logs through slog.Default
	users := auth.NewMemoryUserStore()
	users.Add(user("member-sub", false))
	gone := user("gone-sub", false)
	now := time.Now()
	gone.DeactivatedAt = &now
	users.Add(gone)
	f := &fakeOps{err: ops.Database("Failed to fetch prop")}
	w := newWorld(t, worldOpts{users: users, ops: f, log: slog.Default()})

	var tokens []string
	mint := func(sub, scope string, mods ...func(h, c map[string]any)) string {
		token := w.identity.token(t, sub, scope, mods...)
		tokens = append(tokens, token)
		return token
	}
	var responses []string
	record := func(header http.Header, body string) {
		responses = append(responses, body)
		for name, values := range header {
			responses = append(responses, name+": "+strings.Join(values, ", "))
		}
	}
	send := func(token, body string) {
		rec := w.do("POST", "/mcp", "Bearer "+token, body, legacyHeaders...)
		record(rec.Header(), rec.Body.String())
	}
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_prop","arguments":{"prop_id":1}}}`
	create := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_prop","arguments":{"text":"x","personal":true}}}`

	send(mint("member-sub", bothScopes, func(_, c map[string]any) { c["aud"] = "https://elsewhere.test/mcp" }), toolsList)
	send(mint("member-sub", bothScopes, func(_, c map[string]any) { c["exp"] = time.Now().Unix() - 10 }), toolsList)
	send(mint("member-sub", bothScopes, func(h, _ map[string]any) { h["kid"] = "unknown" }), toolsList)
	send(mint("nobody-sub", bothScopes), toolsList)
	send(mint("gone-sub", bothScopes), toolsList)
	send(mint("member-sub", "openid"), toolsList)
	send(mint("member-sub", "haruspex:read"), create)
	send(mint("member-sub", bothScopes), call)
	send(mint("member-sub", bothScopes), toolsList)
	send("not.a.jwt", toolsList)
	tokens = append(tokens, "not.a.jwt")

	users.FindErr = errors.New("connection refused")
	send(mint("member-sub", bothScopes), toolsList)
	users.FindErr = nil

	// A fresh world, so no key set is cached yet.
	fresh := newWorld(t, worldOpts{users: users, ops: f, log: slog.Default()})
	freshToken := fresh.identity.token(t, "member-sub", bothScopes)
	tokens = append(tokens, freshToken)
	fresh.identity.fail(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusServiceUnavailable) })
	rec := fresh.do("POST", "/mcp", "Bearer "+freshToken, toolsList, legacyHeaders...)
	if rec.Code != 503 {
		t.Fatalf("keys unreachable: %d", rec.Code)
	}
	record(rec.Header(), rec.Body.String())
	w.auth.Wait()
	fresh.auth.Wait()

	logged := logs.String()
	if !strings.Contains(logged, "MCP token refused") || !strings.Contains(logged, "MCP could not fetch identity's keys") {
		t.Fatalf("the refusals were not logged at all; the test is not looking in the right place:\n%s", logged)
	}
	for _, token := range tokens {
		parts := strings.Split(token, ".")
		for _, needle := range append([]string{token}, parts...) {
			if len(needle) < 8 {
				continue
			}
			if strings.Contains(logged, needle) {
				t.Errorf("a token (or part of one) was logged: %.20s…", needle)
			}
			for _, r := range responses {
				if strings.Contains(r, needle) {
					t.Errorf("a token (or part of one) was in a response: %.20s… in %.80s", needle, r)
				}
			}
		}
	}
}
