package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/haruspex/api/internal/auth"
)

// The bounds on what one call or one request can cost: the issues a
// validation collects, the length of its text, the items of an array
// argument, and the messages of a JSON-RPC batch. (The 4 MiB body bound is
// TestMethods' "a body over 4 MiB is 413".)

func defNamed(t *testing.T, name toolName) toolDef {
	t.Helper()
	for _, d := range toolDefs {
		if d.name == name {
			return d
		}
	}
	t.Fatalf("no tool %s", name)
	return toolDef{}
}

func argsJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func repeat[T any](v T, n int) []T {
	out := make([]T, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func TestArrayArgumentsHaveAMaximum(t *testing.T) {
	create, resolve := defNamed(t, toolCreateProp), defNamed(t, toolResolveProp)
	t.Run("1000 options are accepted (the core answers past 20)", func(t *testing.T) {
		if _, problem := validateArguments(create, argsJSON(t, map[string]any{"text": "Will it rain?", "options": repeat("x", maxArrayItems)})); problem != "" {
			t.Errorf("problem = %q", problem)
		}
	})
	t.Run("1001 options are one issue, Zod's own text for .max, and no item is looked at", func(t *testing.T) {
		// Every item is bad too: none of them is reported.
		_, problem := validateArguments(create, argsJSON(t, map[string]any{"text": "Will it rain?", "options": repeat(5, maxArrayItems+1)}))
		if problem != "options: Too big: expected array to have <=1000 items" {
			t.Errorf("problem = %q", problem)
		}
	})
	t.Run("1001 outcomes, with the other members still checked in order", func(t *testing.T) {
		_, problem := validateArguments(resolve, argsJSON(t, map[string]any{"prop_id": "1", "outcomes": repeat(map[string]any{}, maxArrayItems+1), "voided": 1}))
		want := "prop_id: Invalid input: expected number, received string, outcomes: Too big: expected array to have <=1000 items, voided: Invalid input: expected boolean, received number"
		if problem != want {
			t.Errorf("problem = %q\nwant      %q", problem, want)
		}
	})
}

func TestValidationIssuesAreCapped(t *testing.T) {
	resolve := defNamed(t, toolResolveProp)

	t.Run("collection stops one past the cap", func(t *testing.T) {
		v, err := decodeJS(argsJSON(t, map[string]any{"prop_id": 1, "outcomes": repeat(map[string]any{}, maxArrayItems)}))
		if err != nil {
			t.Fatal(err)
		}
		var issues issueList
		resolve.input.check(v, true, nil, &issues)
		if len(issues.list) != maxIssues+1 {
			t.Errorf("collected %d issues, want %d", len(issues.list), maxIssues+1)
		}
	})

	t.Run("the text lists the first 100 in order, then ', …', and fits the byte cap", func(t *testing.T) {
		// 1000 empty outcomes are 2000 issues of the longest kind there is.
		_, problem := validateArguments(resolve, argsJSON(t, map[string]any{"prop_id": 1, "outcomes": repeat(map[string]any{}, maxArrayItems)}))
		var want []string
		for i := 0; len(want) < maxIssues; i++ {
			want = append(want,
				fmt.Sprintf("outcomes.%d.option_id: Invalid input: expected number, received undefined", i),
				fmt.Sprintf("outcomes.%d.outcome: Invalid input: expected boolean, received undefined", i))
		}
		if wantText := strings.Join(want[:maxIssues], ", ") + ", …"; problem != wantText {
			t.Errorf("problem =\n%s\nwant\n%s", problem, wantText)
		}
		if len(problem) > maxIssueTextBytes {
			t.Errorf("%d bytes, over %d", len(problem), maxIssueTextBytes)
		}
	})

	t.Run("exactly the cap is listed in full, with no ', …'", func(t *testing.T) {
		_, problem := validateArguments(defNamed(t, toolCreateProp), argsJSON(t, map[string]any{"text": "Will it rain?", "options": repeat(5, maxIssues)}))
		if strings.HasSuffix(problem, moreIssues) || strings.Count(problem, "options.") != maxIssues ||
			!strings.HasSuffix(problem, fmt.Sprintf("options.%d: Invalid input: expected string, received number", maxIssues-1)) {
			t.Errorf("problem = %q", problem)
		}
	})

	t.Run("one past the cap ends with ', …'", func(t *testing.T) {
		_, problem := validateArguments(defNamed(t, toolCreateProp), argsJSON(t, map[string]any{"text": "Will it rain?", "options": repeat(5, maxIssues+1)}))
		if !strings.HasSuffix(problem, fmt.Sprintf("options.%d: Invalid input: expected string, received number, …", maxIssues-1)) ||
			strings.Contains(problem, fmt.Sprintf("options.%d:", maxIssues)) {
			t.Errorf("problem ends %q", problem[max(0, len(problem)-120):])
		}
	})

	t.Run("a union's own issues obey the cap of the list they join", func(t *testing.T) {
		var issues issueList
		for range maxIssues + 1 {
			issues.add(issue{message: "x"})
		}
		if idOrName.check("", true, []string{"competition"}, &issues) != true || len(issues.list) != maxIssues+1 {
			t.Errorf("a full list grew to %d", len(issues.list))
		}
	})
}

func TestValidationTextIsCapped(t *testing.T) {
	t.Run("whole issues only, then ', …', within the cap", func(t *testing.T) {
		long := strings.Repeat("m", 200)
		var issues []issue
		for i := range maxIssues {
			issues = append(issues, issue{path: []string{fmt.Sprintf("%03d", i)}, message: long})
		}
		text := formatIssues(issues)
		if len(text) > maxIssueTextBytes || !strings.HasSuffix(text, ": "+long+moreIssues) {
			t.Fatalf("%d bytes, ends %q", len(text), text[len(text)-20:])
		}
		// The first issue is 205 bytes ("000: " and the message), each
		// later one 207 with its ", "; as many fit as leave room for ", …".
		fit := 1 + (maxIssueTextBytes-len(moreIssues)-205)/207
		if n := strings.Count(text, long); n != fit {
			t.Errorf("%d issues listed, want %d", n, fit)
		}
	})
	t.Run("a single issue longer than the cap is cut at a character boundary", func(t *testing.T) {
		text := formatIssues([]issue{{message: strings.Repeat("é", maxIssueTextBytes)}})
		if len(text) > maxIssueTextBytes || !utf8.ValidString(text) || !strings.HasSuffix(text, moreIssues) {
			t.Errorf("%d bytes, valid UTF-8 %v, ends %q", len(text), utf8.ValidString(text), text[len(text)-10:])
		}
	})
	t.Run("a text under the cap is untouched", func(t *testing.T) {
		if got := formatIssues([]issue{{path: []string{"a", "0"}, message: "m"}, {message: "root"}}); got != "a.0: m, root" {
			t.Errorf("got %q", got)
		}
	})
}

// batchHeaders are a 2025-03-26 client's, the last version that may batch.
var batchHeaders = []string{
	"Content-Type", "application/json",
	"Accept", "application/json, text/event-stream",
	"MCP-Protocol-Version", "2025-03-26",
}

func batchOf(n int, message func(id int) string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = message(i + 1)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func TestBatchesAreBounded(t *testing.T) {
	users := auth.NewMemoryUserStore()
	users.Add(user("member-sub", false))
	f := &fakeOps{}
	w := newWorld(t, worldOpts{users: users, ops: f})
	token := "Bearer " + w.identity.token(t, "member-sub", bothScopes)
	listCategories := func(id int) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"list_categories","arguments":{}}}`, id)
	}

	t.Run("a batch of 50 calls is served", func(t *testing.T) {
		got := replies(t, w.do("POST", "/mcp", token, batchOf(maxBatchMessages, listCategories), batchHeaders...))
		if len(got) != maxBatchMessages {
			t.Errorf("%d replies", len(got))
		}
		for id, msg := range got {
			if result, _ := msg["result"].(map[string]any); result == nil || result["isError"] == true {
				t.Errorf("reply %v: %v", id, msg)
			}
		}
		if n := len(f.called()); n != maxBatchMessages {
			t.Errorf("%d operations ran", n)
		}
	})
	t.Run("a batch of 51 is refused before anything runs", func(t *testing.T) {
		before := len(f.called())
		for _, body := range []string{
			batchOf(maxBatchMessages+1, listCategories),
			// Data after the array does not hide it: the SDK would read
			// the array and ignore the rest.
			batchOf(maxBatchMessages+1, listCategories) + "garbage",
			// Nor does whitespace before it, or messages that are not
			// calls.
			" \n" + batchOf(maxBatchMessages+1, func(id int) string { return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"ping"}`, id) }),
		} {
			wantResponse(t, w.do("POST", "/mcp", token, body, batchHeaders...), 400,
				"JSON-RPC batch over the limit of 50 messages\n", "Content-Type", "text/plain; charset=utf-8")
		}
		if n := len(f.called()) - before; n != 0 {
			t.Errorf("%d operations ran", n)
		}
	})
}

func TestBatchTooLong(t *testing.T) {
	msg := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	cases := []struct {
		body string
		want bool
	}{
		{batchOf(maxBatchMessages, func(int) string { return msg }), false},
		{batchOf(maxBatchMessages+1, func(int) string { return msg }), true},
		{batchOf(maxBatchMessages+1, func(int) string { return msg }) + "]]", true},
		{"\t" + batchOf(maxBatchMessages+1, func(int) string { return "1" }), true},
		{msg, false},
		{`[`, false},
		{`[]`, false},
		{`{"a":[` + strings.Repeat("1,", 100) + `1]}`, false},
		// Malformed before the limit: the SDK refuses it as malformed.
		{`[` + msg + `,}` + strings.Repeat(","+msg, 60) + `]`, false},
	}
	for _, c := range cases {
		if got := batchTooLong([]byte(c.body)); got != c.want {
			t.Errorf("batchTooLong(%.60s…) = %v, want %v", c.body, got, c.want)
		}
	}
}

// The server's own count of the calls one request dispatches: the backstop
// for a batch the HTTP check could not read.
func TestCallBudget(t *testing.T) {
	ran := 0
	next := func(context.Context, string, mcpsdk.Request) (mcpsdk.Result, error) {
		ran++
		return nil, nil
	}
	handler := callBudget()(next)
	for range maxCallsPerRequest {
		if _, err := handler(ctx, "tools/call", nil); err != nil {
			t.Fatal(err)
		}
	}
	// Other methods are not counted, and are not refused.
	if _, err := handler(ctx, "tools/list", nil); err != nil {
		t.Fatal(err)
	}
	_, err := handler(ctx, "tools/call", nil)
	var rpcErr *jsonrpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != jsonrpc.CodeInvalidRequest || rpcErr.Message != "Too many tool calls in one request: at most 50" {
		t.Errorf("call 51: %v", err)
	}
	if ran != maxCallsPerRequest+1 {
		t.Errorf("next ran %d times", ran)
	}
	// Each server (each request) has a budget of its own.
	if _, err := callBudget()(next)(ctx, "tools/call", nil); err != nil {
		t.Errorf("a fresh budget: %v", err)
	}
}
