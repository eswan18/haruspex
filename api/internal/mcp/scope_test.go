package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The tools keep a token to its scope wherever the request came from. The
// HTTP challenge reads the body with a parser of its own; these are bodies
// built so that a parser could read them two ways, sent through the real
// stack (the gate, the challenge, the SDK) to the real operations on a real
// database. Whatever the SDK dispatches, a tool the token lacks the scope
// for never reaches its operation and writes nothing.

// recordingOps wraps the operations and records every one a request
// reached.
type recordingOps struct {
	next  Operations
	mu    sync.Mutex
	calls []string
}

var _ Operations = (*recordingOps)(nil)

func (r *recordingOps) record(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, name)
}

// take returns what was recorded, sorted, and forgets it.
func (r *recordingOps) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.calls
	r.calls = nil
	slices.Sort(out)
	return out
}

func (r *recordingOps) ListCompetitions(ctx context.Context, c *ops.Caller) ([]ops.CompetitionWithRole, error) {
	r.record("ListCompetitions")
	return r.next.ListCompetitions(ctx, c)
}

func (r *recordingOps) ListCategories(ctx context.Context, c *ops.Caller) ([]ops.Category, error) {
	r.record("ListCategories")
	return r.next.ListCategories(ctx, c)
}

func (r *recordingOps) ListProps(ctx context.Context, c *ops.Caller, competitionIDs, userIDs []ops.NullableID) ([]ops.VProp, error) {
	r.record("ListProps")
	return r.next.ListProps(ctx, c, competitionIDs, userIDs)
}

func (r *recordingOps) GetProp(ctx context.Context, c *ops.Caller, propID int64) (*ops.PropWithOptions, error) {
	r.record("GetProp")
	return r.next.GetProp(ctx, c, propID)
}

func (r *recordingOps) ListForecasts(ctx context.Context, c *ops.Caller, f ops.ForecastFilter) ([]ops.VForecast, error) {
	r.record("ListForecasts")
	return r.next.ListForecasts(ctx, c, f)
}

func (r *recordingOps) CreateProp(ctx context.Context, c *ops.Caller, in ops.PropCreate) (*ops.PropCreated, error) {
	r.record("CreateProp")
	return r.next.CreateProp(ctx, c, in)
}

func (r *recordingOps) ResolveProp(ctx context.Context, c *ops.Caller, propID int64, in ops.ResolveRequest) error {
	r.record("ResolveProp")
	return r.next.ResolveProp(ctx, c, propID, in)
}

// rowCounts is how many rows each table a tool can write holds.
func rowCounts(t *testing.T, d *testdb.DB) [4]int64 {
	t.Helper()
	var n [4]int64
	if err := d.Owner.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM props), (SELECT count(*) FROM prop_options),
		(SELECT count(*) FROM resolutions), (SELECT count(*) FROM resolution_options)`).
		Scan(&n[0], &n[1], &n[2], &n[3]); err != nil {
		t.Fatal(err)
	}
	return n
}

// replies is every JSON-RPC response in an event-stream reply (a batch's
// arrive one event each, or as one array), by id.
func replies(t *testing.T, rec *httptest.ResponseRecorder) map[float64]map[string]any {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("status %d, Content-Type %q, body %s", rec.Code, ct, rec.Body.String())
	}
	out := map[float64]map[string]any{}
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var batch []map[string]any
		if strings.HasPrefix(data, "[") {
			if err := json.Unmarshal([]byte(data), &batch); err != nil {
				t.Fatalf("event data %q: %v", data, err)
			}
		} else {
			var one map[string]any
			if err := json.Unmarshal([]byte(data), &one); err != nil {
				t.Fatalf("event data %q: %v", data, err)
			}
			batch = []map[string]any{one}
		}
		for _, msg := range batch {
			id, _ := msg["id"].(float64)
			out[id] = msg
		}
	}
	return out
}

// toolError is the text of a tools/call reply that is a tool error, or ""
// with a description of what it was instead.
func toolError(msg map[string]any) (string, string) {
	result, _ := msg["result"].(map[string]any)
	if result == nil || result["isError"] != true {
		return "", fmt.Sprintf("not a tool error: %v", msg)
	}
	content, _ := result["content"].([]any)
	if len(content) != 1 {
		return "", fmt.Sprintf("content %v", content)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	return text, ""
}

func TestEveryToolEnforcesItsScopeWhateverTheBody(t *testing.T) {
	env := opstest.New(t) // skips without Docker
	rec := &recordingOps{next: env.Svc}
	w := newWorld(t, worldOpts{
		users:       auth.NewPGUserStore(env.DB.App),
		ops:         rec,
		suggestions: SuggestionsFrom(env.Svc),
		now:         env.Clock.Now,
	})
	reader := env.DB.CreateUser(t, testdb.UserOpts{})
	// Granted, so that create_prop would really write if it ran.
	env.DB.SetFeatureFlag(t, "personal-props", &reader.ID, true)
	prop := env.DB.CreatePersonalProp(t, reader.ID, testdb.PropOpts{})
	readOnly := w.identity.token(t, reader.IDPUserID, ops.ScopeRead)
	writeOnly := w.identity.token(t, reader.IDPUserID, ops.ScopeWrite)

	call := func(id int, params string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":%s}`, id, params)
	}
	createArgs := `"arguments":{"text":"Will it rain on the parade?","personal":true}`
	create := `{"name":"create_prop",` + createArgs + `}`
	resolve := fmt.Sprintf(`{"name":"resolve_prop","arguments":{"prop_id":%d,"resolution":true}}`, prop.ID)
	getProp := fmt.Sprintf(`{"name":"get_prop","arguments":{"prop_id":%d}}`, prop.ID)
	listCategories := `{"name":"list_categories","arguments":{}}`

	const (
		single = "2025-11-25"
		// Batches are served only to 2025-03-26 and earlier.
		batch = "2025-03-26"
	)
	type bodyCase struct {
		name, version, body string
		// challenged: the HTTP 403 for scope, before the SDK saw the body.
		challenged string
		// refused is the id whose reply must be the tool's own refusal;
		// allowed, if not zero, an id whose call must have succeeded.
		refused, allowed float64
		// ran is every operation the request may reach (the allowed
		// call's), sorted; written is how many props it may add.
		ran     []string
		written int64
	}

	cases := []struct {
		token, refusal string
		bodies         []bodyCase
	}{
		{
			token:   readOnly,
			refusal: "This needs the haruspex:write scope. Reconnect and grant it.",
			bodies: []bodyCase{
				{name: "a: a normal body", version: single, body: call(1, create), challenged: scopeChallengeW},
				{name: "a: a normal body (resolve_prop)", version: single, body: call(1, resolve), challenged: scopeChallengeW},
				{name: "b: params names differing in case", version: single, refused: 1,
					body: call(1, `{"name":"create_prop","Name":"list_categories",`+createArgs+`}`)},
				{name: "b: params names differing in case (resolve_prop)", version: single, refused: 1,
					body: call(1, fmt.Sprintf(`{"Name":"get_prop","name":"resolve_prop","arguments":{"prop_id":%d,"resolution":true}}`, prop.ID))},
				{name: "b: method names differing in case", version: single, refused: 1,
					body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","Method":"tools/list","params":` + create + `}`},
				{name: "c: a second message after the first", version: single, refused: 1,
					body: call(1, create) + call(2, listCategories)},
				{name: "c: garbage after the message", version: single, refused: 1,
					body: call(1, create) + ` garbage`},
				{name: "d: a batch, challenged on its refused call", version: batch, challenged: scopeChallengeW,
					body: `[` + call(1, listCategories) + `,` + call(2, create) + `]`},
				{name: "d: a batch whose refused call has names differing in case", version: batch, refused: 2, allowed: 1,
					ran:  []string{"ListCategories"},
					body: `[` + call(1, listCategories) + `,` + call(2, `{"name":"create_prop","NAME":"list_categories",`+createArgs+`}`) + `]`},
				{name: "d: a batch with data after it", version: batch, refused: 2, allowed: 1,
					ran:  []string{"ListCategories"},
					body: `[` + call(1, listCategories) + `,` + call(2, resolve) + `] {}`},
			},
		},
		{
			token:   writeOnly,
			refusal: "This needs the haruspex:read scope. Reconnect and grant it.",
			bodies: []bodyCase{
				{name: "a: a normal body", version: single, body: call(1, getProp), challenged: scopeChallengeR},
				{name: "b: params names differing in case", version: single, refused: 1,
					body: call(1, fmt.Sprintf(`{"name":"get_prop","Name":"create_prop","arguments":{"prop_id":%d}}`, prop.ID))},
				{name: "b: method names differing in case", version: single, refused: 1,
					body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","METHOD":"ping","params":` + listCategories + `}`},
				{name: "c: a second message after the first", version: single, refused: 1,
					body: call(1, getProp) + call(2, create)},
				{name: "c: garbage after the message", version: single, refused: 1,
					body: call(1, listCategories) + `]]`},
				{name: "d: a batch, challenged on its refused call", version: batch, challenged: scopeChallengeR,
					body: `[` + call(1, create) + `,` + call(2, listCategories) + `]`},
				// The allowed create_prop reads its prop back (GetProp,
				// ListForecasts); the refused list_categories never runs.
				{name: "d: a batch whose refused call has names differing in case", version: batch, refused: 2, allowed: 1,
					ran: []string{"CreateProp", "GetProp", "ListForecasts"}, written: 1,
					body: `[` + call(1, create) + `,` + call(2, `{"name":"list_categories","Name":"create_prop","arguments":{}}`) + `]`},
				{name: "d: a batch with data after it", version: batch, refused: 2, allowed: 1,
					ran: []string{"CreateProp", "GetProp", "ListForecasts"}, written: 1,
					body: `[` + call(1, create) + `,` + call(2, `{"name":"list_competitions","arguments":{}}`) + `]x`},
			},
		},
	}

	for _, c := range cases {
		scope := ops.ScopeRead
		if c.token == writeOnly {
			scope = ops.ScopeWrite
		}
		for _, b := range c.bodies {
			t.Run(scope+" only/"+b.name, func(t *testing.T) {
				rec.take()
				before := rowCounts(t, env.DB)
				res := w.do("POST", "/mcp", "Bearer "+c.token, b.body,
					"Content-Type", "application/json", "Accept", "application/json, text/event-stream", "MCP-Protocol-Version", b.version)
				if b.challenged != "" {
					wantResponse(t, res, 403, scopeBody, "WWW-Authenticate", b.challenged)
				} else {
					got := replies(t, res)
					text, problem := toolError(got[b.refused])
					if problem != "" || text != c.refusal {
						t.Errorf("reply to %v: %q %s, want the refusal %q", b.refused, text, problem, c.refusal)
					}
					if b.allowed != 0 {
						result, _ := got[b.allowed]["result"].(map[string]any)
						if result == nil || result["isError"] == true {
							t.Errorf("the allowed call did not succeed: %v", got[b.allowed])
						}
					}
				}
				if ran := rec.take(); !reflect.DeepEqual(ran, b.ran) && !(len(ran) == 0 && len(b.ran) == 0) {
					t.Errorf("operations run = %v, want %v", ran, b.ran)
				}
				after := rowCounts(t, env.DB)
				want := before
				want[0] += b.written
				if after != want {
					t.Errorf("rows (props, prop_options, resolutions, resolution_options) = %v, want %v", after, want)
				}
			})
		}
	}
}

// The challenge's parser answers only for calls it can read one way.
func TestConfidentToolCalls(t *testing.T) {
	req := func(params string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":` + params + `}`
	}
	cases := []struct {
		name, body string
		want       []string
	}{
		{"a single call", req(`{"name":"create_prop","arguments":{}}`), []string{"create_prop"}},
		{"a batch, with what is not a call left out", `[` + req(`{"name":"get_prop"}`) + `,{"jsonrpc":"2.0","id":2,"method":"tools/list"},` + req(`{"name":"resolve_prop"}`) + `]`,
			[]string{"get_prop", "resolve_prop"}},
		{"whitespace around the value", " \n" + req(`{"name":"get_prop"}`) + "\t\n", []string{"get_prop"}},
		{"escapes read as both parsers read them", `{"jsonrpc":"2.0","id":"a","method":"tools\/call","params":{"name":"get_prop"}}`, []string{"get_prop"}},
		{"members inside arguments are not looked at", req(`{"name":"get_prop","arguments":{"prop_id":1,"Prop_ID":2,"ü":3}}`), []string{"get_prop"}},
		{"params names differing in case", req(`{"name":"get_prop","Name":"create_prop"}`), nil},
		{"params name only in another case", req(`{"NAME":"create_prop"}`), nil},
		{"params name given twice", req(`{"name":"get_prop","name":"create_prop"}`), nil},
		{"params name given twice, once escaped", req(`{"name":"get_prop","name":"create_prop"}`), nil},
		{"method names differing in case", `{"jsonrpc":"2.0","id":1,"method":"tools/call","Method":"ping","params":{"name":"get_prop"}}`, nil},
		{"method only in another case", `{"jsonrpc":"2.0","id":1,"Method":"tools/call","params":{"name":"get_prop"}}`, nil},
		{"a member name that is not ASCII", `{"jsonrpc":"2.0","id":1,"method":"tools/call","méthode":"x","params":{"name":"get_prop"}}`, nil},
		{"a params member name that is not ASCII (Kelvin sign)", req(`{"name":"get_prop","Kind":1}`), nil},
		{"another member differing in case is enough", req(`{"name":"get_prop","arguments":{},"Arguments":{}}`), nil},
		{"data after the value", req(`{"name":"get_prop"}`) + req(`{"name":"create_prop"}`), nil},
		{"garbage after the value", req(`{"name":"get_prop"}`) + "x", nil},
		{"a batch with data after it", `[` + req(`{"name":"get_prop"}`) + `]{}`, nil},
		{"invalid UTF-8", req(`{"name":"get_prop","x":"` + "\xff" + `"}`), nil},
		{"not JSON", `{"jsonrpc":`, nil},
		{"a notification", `{"jsonrpc":"2.0","method":"tools/call","params":{"name":"get_prop"}}`, nil},
		{"a null id", `{"jsonrpc":"2.0","id":null,"method":"tools/call","params":{"name":"get_prop"}}`, nil},
		{"a fractional id", `{"jsonrpc":"2.0","id":1.5,"method":"tools/call","params":{"name":"get_prop"}}`, nil},
		{"the wrong version", `{"jsonrpc":"1.0","id":1,"method":"tools/call","params":{"name":"get_prop"}}`, nil},
		{"a method that is not a string", `{"jsonrpc":"2.0","id":1,"method":["tools/call"],"params":{"name":"get_prop"}}`, nil},
		{"no params", `{"jsonrpc":"2.0","id":1,"method":"tools/call"}`, nil},
		{"params that are not an object", req(`["get_prop"]`), nil},
		{"a name that is not a string", req(`{"name":null}`), nil},
		{"a scalar", `5`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := confidentToolCalls([]byte(c.body)); !reflect.DeepEqual(got, c.want) {
				t.Errorf("confidentToolCalls(%s) = %q, want %q", c.body, got, c.want)
			}
		})
	}
}
