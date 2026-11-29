package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// callDirect runs one tool's handler with the given token scopes, skipping
// the HTTP scope challenge: what lib/mcp/server.test.ts did with an
// in-memory transport that had no challenge support.
func callDirect(t *testing.T, h *Handler, caller *ops.Caller, name string, args map[string]any, scopes ...string) *mcpsdk.CallToolResult {
	t.Helper()
	var def *toolDef
	for i := range toolDefs {
		if string(toolDefs[i].name) == name {
			def = &toolDefs[i]
		}
	}
	if def == nil {
		t.Fatalf("no tool %s", name)
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	tl := &tools{h: h, caller: caller}
	res, err := tl.handler(*def, auth.BearerClaims{Scopes: scopes})(context.Background(), &mcpsdk.CallToolRequest{Params: &mcpsdk.CallToolParamsRaw{Name: name, Arguments: raw}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func resultTexts(res *mcpsdk.CallToolResult) []string {
	var out []string
	for _, c := range res.Content {
		out = append(out, c.(*mcpsdk.TextContent).Text)
	}
	return out
}

var bearerMember = &ops.Caller{User: ops.User{ID: 7, Name: "Member"}, View: ops.ViewMember, Bearer: true}

// lib/mcp/server.test.ts: the write tools check the scope themselves.
func TestBuildMcpServerWriteScopeBackstop(t *testing.T) {
	t.Run("refuses create_prop without haruspex:write even when no challenge ran", func(t *testing.T) {
		f := &fakeOps{}
		res := callDirect(t, New(Options{Ops: f}), bearerMember, "create_prop", map[string]any{"text": "Will it rain?", "personal": true}, "haruspex:read")
		if !res.IsError || !reflect.DeepEqual(resultTexts(res), []string{"This needs the haruspex:write scope. Reconnect and grant it."}) {
			t.Errorf("result = %v %q", res.IsError, resultTexts(res))
		}
		if len(f.called()) != 0 {
			t.Errorf("ops called: %v", f.called())
		}
	})
	t.Run("refuses resolve_prop without haruspex:write", func(t *testing.T) {
		f := &fakeOps{}
		res := callDirect(t, New(Options{Ops: f}), bearerMember, "resolve_prop", map[string]any{"prop_id": 1, "resolution": true}, "haruspex:read")
		if !res.IsError || len(f.called()) != 0 {
			t.Errorf("result = %v %q, ops %v", res.IsError, resultTexts(res), f.called())
		}
	})
	t.Run("runs create_prop when the token has haruspex:write", func(t *testing.T) {
		f := &fakeOps{err: ops.ValidationFields("Please fix the validation errors", map[string][]string{"text": {"Proposition text must be at least 8 characters long"}})}
		res := callDirect(t, New(Options{Ops: f}), bearerMember, "create_prop", map[string]any{"text": "Short", "personal": true}, "haruspex:write")
		if !res.IsError || !reflect.DeepEqual(resultTexts(res), []string{"text: Proposition text must be at least 8 characters long"}) {
			t.Errorf("result = %v %q", res.IsError, resultTexts(res))
		}
		if len(f.created) != 1 || f.created[0].Text != "Short" || !f.created[0].Personal {
			t.Errorf("created = %+v", f.created)
		}
	})
	// CHANGED ON PURPOSE: the old SDK validated the arguments before the
	// write tools' backstop ran. The scope check is now the authority and
	// comes first, so a token without the scope learns nothing about the
	// arguments (docs/rewrite/notes/mcp.md, "Every tool checks its own
	// scope").
	t.Run("the scope check comes before argument validation", func(t *testing.T) {
		res := callDirect(t, New(Options{Ops: &fakeOps{}}), bearerMember, "create_prop", map[string]any{"personal": true}, "haruspex:read")
		if !reflect.DeepEqual(resultTexts(res), []string{"This needs the haruspex:write scope. Reconnect and grant it."}) {
			t.Errorf("result = %q", resultTexts(res))
		}
		res = callDirect(t, New(Options{Ops: &fakeOps{}}), bearerMember, "create_prop", map[string]any{"personal": true}, "haruspex:write")
		if !reflect.DeepEqual(resultTexts(res), []string{"Input validation error: Invalid arguments for tool create_prop: text: Invalid input: expected string, received undefined"}) {
			t.Errorf("with the scope: result = %q", resultTexts(res))
		}
	})
}

// Every tool, read tools too, refuses a token without its scope where it
// runs, before validating its arguments and before any operation.
func TestEveryToolChecksItsOwnScope(t *testing.T) {
	admin := &ops.Caller{User: ops.User{ID: 8, Name: "Admin", IsAdmin: true}, View: ops.ViewMember, Bearer: true}
	for _, d := range toolDefs {
		other := ops.ScopeRead
		if d.scope == ops.ScopeRead {
			other = ops.ScopeWrite
		}
		want := "This needs the " + d.scope + " scope. Reconnect and grant it."
		t.Run(string(d.name), func(t *testing.T) {
			f := &fakeOps{}
			listed := false
			h := New(Options{Ops: f, Suggestions: func(context.Context, *ops.Caller) ([]Suggestion, error) {
				listed = true
				return nil, nil
			}})
			// Arguments that would fail validation: the scope is checked
			// first, so they are never looked at.
			res := callDirect(t, h, admin, string(d.name), map[string]any{"prop_id": "x", "limit": 0, "text": 5}, other)
			if !res.IsError || !reflect.DeepEqual(resultTexts(res), []string{want}) {
				t.Errorf("result = %v %q, want %q", res.IsError, resultTexts(res), want)
			}
			if len(f.called()) != 0 || listed {
				t.Errorf("an operation ran: %v (suggestions listed: %v)", f.called(), listed)
			}
		})
	}
	if needsScope(ops.ScopeRead) != "This needs the haruspex:read scope. Reconnect and grant it." ||
		needsScope(ops.ScopeWrite) != "This needs the haruspex:write scope. Reconnect and grant it." {
		t.Errorf("texts: %q, %q", needsScope(ops.ScopeRead), needsScope(ops.ScopeWrite))
	}
}

// create_prop hands the core what the old tool built: kind binary unless
// given, notify_members false unless true, notes and dates absent as null,
// the options untouched (the core trims them).
func TestCreatePropInput(t *testing.T) {
	f := &fakeOps{prop: &ops.PropWithOptions{VProp: ops.VProp{PropID: 42, PropKind: ops.KindBinary}}}
	h := New(Options{Ops: f})
	callDirect(t, h, bearerMember, "create_prop", map[string]any{"text": "A long enough text", "personal": true}, "haruspex:write")
	got := f.created[0]
	if !got.Kind.Set || got.Kind.Value != ops.KindBinary || got.NotifyMembers || got.Notes != nil || got.ForecastsDueDate != nil ||
		got.ResolutionDueDate != nil || got.Options != nil || got.CategoryID != nil || got.CompetitionID != nil || !got.Personal {
		t.Errorf("defaults = %+v", got)
	}
	callDirect(t, h, bearerMember, "create_prop", map[string]any{
		"text": "A long enough text", "personal": true, "kind": "any_of", "options": []string{" a ", "b"},
		"notes": "", "notify_members": true, "forecasts_due_date": "2027-01-31T23:59:00.9999-05:00",
	}, "haruspex:write")
	got = f.created[1]
	wantDue := time.Date(2027, 2, 1, 4, 59, 0, 999_000_000, time.UTC)
	if got.Kind.Value != ops.KindAnyOf || !reflect.DeepEqual(got.Options, []string{" a ", "b"}) || got.Notes == nil || *got.Notes != "" ||
		!got.NotifyMembers || got.ForecastsDueDate == nil || !got.ForecastsDueDate.Equal(wantDue) {
		t.Errorf("given = %+v (due %v)", got, got.ForecastsDueDate)
	}
}

// A failing operation's message is the tool error, verbatim.
func TestOperationFailures(t *testing.T) {
	f := &fakeOps{err: ops.Database("Failed to retrieve competitions")}
	h := New(Options{Ops: f})
	for name, want := range map[string]string{
		"list_competitions": "Failed to retrieve competitions",
		"list_props":        "Failed to retrieve competitions", // the same fake error, through ListProps
	} {
		res := callDirect(t, h, bearerMember, name, map[string]any{}, "haruspex:read")
		if !res.IsError || !reflect.DeepEqual(resultTexts(res), []string{want}) {
			t.Errorf("%s: %v %q", name, res.IsError, resultTexts(res))
		}
	}
	// The second read get_prop makes (the caller's forecast) fails with the
	// prop read's text, as the single old transaction did.
	f2 := &fakeOps{prop: &ops.PropWithOptions{VProp: ops.VProp{PropID: 1}}}
	h2 := New(Options{Ops: forecastsFail{f2}})
	res := callDirect(t, h2, bearerMember, "get_prop", map[string]any{"prop_id": 1}, "haruspex:read")
	if !reflect.DeepEqual(resultTexts(res), []string{"Failed to fetch prop"}) {
		t.Errorf("get_prop: %q", resultTexts(res))
	}
	// A non-ops error gets the operation's generic text.
	h3 := New(Options{Ops: &fakeOps{err: errors.New("driver: connection reset")}})
	res = callDirect(t, h3, bearerMember, "list_categories", map[string]any{}, "haruspex:read")
	if !reflect.DeepEqual(resultTexts(res), []string{"Failed to fetch categories"}) {
		t.Errorf("list_categories: %q", resultTexts(res))
	}
}

type forecastsFail struct{ *fakeOps }

func (forecastsFail) ListForecasts(context.Context, *ops.Caller, ops.ForecastFilter) ([]ops.VForecast, error) {
	return nil, ops.Database("Failed to retrieve forecasts")
}

// The admin tool's seam: filter, order, limit, summary and the refusal, with
// a fake source. (tools_test.go runs it against the real view.)
func TestListSuggestedPropsTool(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	accepted, rejected := "accepted", "rejected"
	decider := "Ada"
	rows := []SuggestionRow{
		{ID: 1, PropText: "one", CreatedAt: at("2026-11-01T10:00:00.000500Z"), UserID: 3, UserName: "Sam", UserEmail: "sam@example.com"},
		{ID: 2, PropText: "two", CreatedAt: at("2026-11-02T10:00:00Z"), UserID: 3, UserName: "Sam", UserEmail: "sam@example.com", Status: &accepted, DecidedAt: ptrTo(at("2026-11-03T00:00:00Z")), DecidedByName: &decider},
		{ID: 3, PropText: "three", CreatedAt: at("2026-11-01T10:00:00.000900Z"), UserID: 4, UserName: "Kim", UserEmail: "kim@example.com"},
		{ID: 4, PropText: "four", CreatedAt: at("2026-10-01T00:00:00Z"), UserID: 4, UserName: "Kim", UserEmail: "kim@example.com", Status: &rejected, DecidedAt: ptrTo(at("2026-10-02T00:00:00Z"))},
	}
	var asked *ops.Caller
	lister := func(_ context.Context, caller *ops.Caller) ([]Suggestion, error) {
		asked = caller
		out := make([]Suggestion, len(rows))
		for i, r := range rows {
			out[i] = NewSuggestion(r)
		}
		return out, nil
	}
	admin := &ops.Caller{User: ops.User{ID: 1, IsAdmin: true}, View: ops.ViewMember, Bearer: true}
	h := New(Options{Ops: &fakeOps{}, Suggestions: lister})
	call := func(args map[string]any) ([]string, suggestionsOutput) {
		res := callDirect(t, h, admin, "list_suggested_props", args, "haruspex:read")
		var out suggestionsOutput
		raw, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(raw, &out)
		return resultTexts(res), out
	}
	ids := func(out suggestionsOutput) []int64 {
		var got []int64
		for _, s := range out.Suggestions {
			got = append(got, s.ID)
		}
		return got
	}

	texts, out := call(map[string]any{})
	// 1 and 3 were suggested in the same millisecond: then by id, descending.
	if !reflect.DeepEqual(ids(out), []int64{3, 1}) || out.Truncated || texts[0] != "2 undecided suggestion(s)" {
		t.Errorf("default: %v %v %q", ids(out), out.Truncated, texts[0])
	}
	if asked != admin {
		t.Error("the source was not asked for the caller")
	}
	if texts[1] != `{"suggestions":[{"id":3,"text":"three","notes":null,"suggested_by":{"id":4,"name":"Kim","email":"kim@example.com"},"suggested_at":"2026-11-01T10:00:00.000Z","status":"undecided","decided_at":null,"decided_by":null},{"id":1,"text":"one","notes":null,"suggested_by":{"id":3,"name":"Sam","email":"sam@example.com"},"suggested_at":"2026-11-01T10:00:00.000Z","status":"undecided","decided_at":null,"decided_by":null}],"truncated":false}` {
		t.Errorf("text = %s", texts[1])
	}
	texts, out = call(map[string]any{"status": "all", "limit": 2})
	if !reflect.DeepEqual(ids(out), []int64{2, 3}) || !out.Truncated || texts[0] != "2 suggestion(s) of 4" {
		t.Errorf("all: %v %v %q", ids(out), out.Truncated, texts[0])
	}
	if out.Suggestions[0].DecidedBy == nil || *out.Suggestions[0].DecidedBy != "Ada" || *out.Suggestions[0].DecidedAt != "2026-11-03T00:00:00.000Z" {
		t.Errorf("decided = %+v", out.Suggestions[0])
	}
	texts, out = call(map[string]any{"status": "rejected"})
	if !reflect.DeepEqual(ids(out), []int64{4}) || texts[0] != "1 rejected suggestion(s)" || out.Suggestions[0].DecidedBy != nil {
		t.Errorf("rejected: %v %q %+v", ids(out), texts[0], out.Suggestions)
	}
	texts, _ = call(map[string]any{"status": "accepted", "limit": 1})
	if texts[0] != "1 accepted suggestion(s)" {
		t.Errorf("accepted: %q", texts[0])
	}

	t.Run("the source's refusal and failure are shown as they are", func(t *testing.T) {
		for _, err := range []error{ops.Unauthorized("Only admins can view suggested props"), ops.Database("Failed to retrieve suggested props")} {
			h := New(Options{Ops: &fakeOps{}, Suggestions: func(context.Context, *ops.Caller) ([]Suggestion, error) { return nil, err }})
			res := callDirect(t, h, admin, "list_suggested_props", map[string]any{}, "haruspex:read")
			if !res.IsError || resultTexts(res)[0] != err.(*ops.Error).Message {
				t.Errorf("%v: %q", err, resultTexts(res))
			}
		}
	})
	t.Run("it is offered to site admins only, and to nobody while unwired", func(t *testing.T) {
		names := func(c *ops.Caller, wired bool) (out []string) {
			for _, d := range toolsFor(c, wired) {
				out = append(out, string(d.name))
			}
			return out
		}
		if got := names(admin, true); !reflect.DeepEqual(got, adminTools) {
			t.Errorf("admin, wired: %v", got)
		}
		if got := names(bearerMember, true); !reflect.DeepEqual(got, memberTools) {
			t.Errorf("member: %v", got)
		}
		if got := names(admin, false); !reflect.DeepEqual(got, memberTools) {
			t.Errorf("admin, unwired: %v", got)
		}
	})
}
