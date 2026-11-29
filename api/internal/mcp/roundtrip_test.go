package mcp

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/ops"
)

var (
	memberTools = []string{"list_competitions", "list_categories", "list_props", "get_prop", "create_prop", "resolve_prop"}
	adminTools  = append(append([]string{}, memberTools...), "list_suggested_props")
)

func names(tools []*mcpsdk.Tool) []string {
	out := make([]string, len(tools))
	for i, tool := range tools {
		out[i] = tool.Name
	}
	return out
}

func texts(t *testing.T, res *mcpsdk.CallToolResult) []string {
	t.Helper()
	var out []string
	for _, c := range res.Content {
		text, ok := c.(*mcpsdk.TextContent)
		if !ok {
			t.Fatalf("content %T", c)
		}
		out = append(out, text.Text)
	}
	return out
}

// A real MCP client (the Go SDK's) against /mcp over HTTP, in both protocol
// eras: initialize (or server/discover), tools/list, tools/call, for a
// member and for a site admin. Their tool lists differ by exactly the admin
// tool.
func TestRoundTripWithARealClient(t *testing.T) {
	users := auth.NewMemoryUserStore()
	users.Add(user("member-sub", false))
	users.Add(user("admin-sub", true))
	f := &fakeOps{categories: []ops.Category{{ID: 1, Name: "Politics"}}}
	w := newWorld(t, worldOpts{users: users, ops: f, suggestions: emptySuggestions})
	srv := httptest.NewServer(w.mux)
	t.Cleanup(srv.Close)

	for era, version := range map[string]string{"2026-07-28 (the client's latest)": "", "2025-11-25": "2025-11-25"} {
		t.Run(era, func(t *testing.T) {
			member := connect(t, srv, w.identity.token(t, "member-sub", bothScopes), version)
			admin := connect(t, srv, w.identity.token(t, "admin-sub", "haruspex:read"), version)

			t.Run("the server is haruspex 1.0.0, offering tools and nothing else", func(t *testing.T) {
				init := member.InitializeResult()
				if init.ServerInfo == nil || init.ServerInfo.Name != "haruspex" || init.ServerInfo.Version != "1.0.0" {
					t.Errorf("serverInfo = %+v", init.ServerInfo)
				}
				if init.Instructions != "" {
					t.Errorf("instructions = %q", init.Instructions)
				}
				caps := init.Capabilities
				if caps == nil || caps.Tools == nil || !caps.Tools.ListChanged {
					t.Fatalf("capabilities = %+v", caps)
				}
				if caps.Logging != nil || caps.Prompts != nil || caps.Resources != nil || caps.Completions != nil {
					t.Errorf("capabilities beyond tools: %+v", caps)
				}
			})

			t.Run("a member is offered six tools, a site admin those six and list_suggested_props", func(t *testing.T) {
				m, err := member.ListTools(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				a, err := admin.ListTools(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := names(m.Tools); !reflect.DeepEqual(got, memberTools) {
					t.Errorf("member tools = %v", got)
				}
				if got := names(a.Tools); !reflect.DeepEqual(got, adminTools) {
					t.Errorf("admin tools = %v", got)
				}
				readOnly := map[string]bool{}
				for _, tool := range m.Tools {
					readOnly[tool.Name] = tool.Annotations.ReadOnlyHint
				}
				want := map[string]bool{"list_competitions": true, "list_categories": true, "list_props": true, "get_prop": true, "create_prop": false, "resolve_prop": false}
				if !reflect.DeepEqual(readOnly, want) {
					t.Errorf("readOnlyHint = %v", readOnly)
				}
			})

			t.Run("returns list_categories as structured content and the same data as text", func(t *testing.T) {
				res, err := member.CallTool(ctx, &mcpsdk.CallToolParams{Name: "list_categories", Arguments: map[string]any{}})
				if err != nil {
					t.Fatal(err)
				}
				if res.IsError {
					t.Fatalf("isError: %v", texts(t, res))
				}
				structured, _ := json.Marshal(res.StructuredContent)
				if string(structured) != `{"categories":[{"id":1,"name":"Politics"}]}` {
					t.Errorf("structuredContent = %s", structured)
				}
				if got := texts(t, res); !reflect.DeepEqual(got, []string{"1 category", `{"categories":[{"id":1,"name":"Politics"}]}`}) {
					t.Errorf("content = %q", got)
				}
			})

			t.Run("turns a tool failure into an isError result", func(t *testing.T) {
				res, err := member.CallTool(ctx, &mcpsdk.CallToolParams{Name: "get_prop", Arguments: map[string]any{"prop_id": 9}})
				if err != nil {
					t.Fatal(err)
				}
				if !res.IsError || !reflect.DeepEqual(texts(t, res), []string{"No prop 9 (or not one you can see)"}) {
					t.Errorf("result = %v %q", res.IsError, texts(t, res))
				}
				if res.StructuredContent != nil {
					t.Errorf("structuredContent on an error: %v", res.StructuredContent)
				}
			})

			t.Run("an argument the schema refuses is a tool error naming it", func(t *testing.T) {
				res, err := member.CallTool(ctx, &mcpsdk.CallToolParams{Name: "list_props", Arguments: map[string]any{"limit": 0}})
				if err != nil {
					t.Fatal(err)
				}
				if !res.IsError || !reflect.DeepEqual(texts(t, res), []string{"Input validation error: Invalid arguments for tool list_props: limit: Too small: expected number to be >=1"}) {
					t.Errorf("result = %v %q", res.IsError, texts(t, res))
				}
			})

			t.Run("the admin tool is unknown to a member", func(t *testing.T) {
				_, err := member.CallTool(ctx, &mcpsdk.CallToolParams{Name: "list_suggested_props", Arguments: map[string]any{}})
				if err == nil || !strings.Contains(err.Error(), "Tool list_suggested_props not found") {
					t.Errorf("err = %v", err)
				}
			})

			t.Run("and answers a site admin", func(t *testing.T) {
				res, err := admin.CallTool(ctx, &mcpsdk.CallToolParams{Name: "list_suggested_props", Arguments: map[string]any{}})
				if err != nil {
					t.Fatal(err)
				}
				if res.IsError || !reflect.DeepEqual(texts(t, res), []string{"0 undecided suggestion(s)", `{"suggestions":[],"truncated":false}`}) {
					t.Errorf("result = %v %q", res.IsError, texts(t, res))
				}
			})
		})
	}
}

// The schemas reach the wire exactly as declared, member order included,
// and the replies are framed as the old server framed them: an event stream
// for a 2025-era POST, plain JSON for a 2026-07-28 one, never a session id.
func TestWireFormat(t *testing.T) {
	users := auth.NewMemoryUserStore()
	users.Add(user("admin-sub", true))
	f := &fakeOps{categories: []ops.Category{{ID: 1, Name: "Politics"}}}
	w := newWorld(t, worldOpts{users: users, ops: f, suggestions: emptySuggestions})
	token := w.identity.token(t, "admin-sub", bothScopes)

	t.Run("2025-11-25: an event stream, with the old headers", func(t *testing.T) {
		rec := w.rpc(token, "tools/list", nil)
		wantHeaders := map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-cache, no-transform", "X-Accel-Buffering": "no", "Mcp-Session-Id": ""}
		for name, want := range wantHeaders {
			if got := rec.Header().Get(name); got != want {
				t.Errorf("%s = %q, want %q", name, got, want)
			}
		}
		raw := rec.Body.String()
		for _, g := range loadGolden(t) {
			for _, schema := range []json.RawMessage{g.InputSchema, g.OutputSchema} {
				if c := compact(t, schema); !strings.Contains(raw, c) {
					t.Errorf("%s: schema not on the wire verbatim: %s", g.Name, c)
				}
			}
		}
		msg := sseData(t, rec)
		result := msg["result"].(map[string]any)
		if result["cacheScope"] != "private" || result["ttlMs"] != float64(0) {
			t.Errorf("cache hints = %v %v", result["cacheScope"], result["ttlMs"])
		}
		// Every tool, every member, as the old list had them, apart from the
		// one known annotation difference.
		goldenRaw, _ := os.ReadFile("testdata/tools.golden.json")
		var golden struct {
			Tools []map[string]any `json:"tools"`
		}
		if err := json.Unmarshal(goldenRaw, &golden); err != nil {
			t.Fatal(err)
		}
		for _, tool := range golden.Tools {
			knownAnnotationDifference(tool["annotations"].(map[string]any))
		}
		got := result["tools"].([]any)
		if len(got) != len(golden.Tools) {
			t.Fatalf("%d tools on the wire, %d in the golden list", len(got), len(golden.Tools))
		}
		for i := range got {
			if !reflect.DeepEqual(got[i], any(golden.Tools[i])) {
				gotJSON, _ := json.Marshal(got[i])
				wantJSON, _ := json.Marshal(golden.Tools[i])
				t.Errorf("tool %d on the wire:\n got %s\nwant %s", i, gotJSON, wantJSON)
			}
		}
	})
	t.Run("2026-07-28: plain JSON, and the list may not be shared", func(t *testing.T) {
		body := `{"jsonrpc":"2.0","id":7,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
		rec := w.do("POST", "/mcp", "Bearer "+token, body,
			"Content-Type", "application/json", "Accept", "application/json, text/event-stream",
			"MCP-Protocol-Version", "2026-07-28", "Mcp-Method", "tools/list")
		if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
			t.Fatalf("Content-Type = %q: %s", ct, rec.Body.String())
		}
		var msg struct {
			Result struct {
				ResultType string           `json:"resultType"`
				CacheScope string           `json:"cacheScope"`
				TTLMs      *int             `json:"ttlMs"`
				Tools      []map[string]any `json:"tools"`
				Meta       map[string]any   `json:"_meta"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &msg); err != nil {
			t.Fatalf("%v: %s", err, rec.Body.String())
		}
		r := msg.Result
		if r.ResultType != "complete" || r.CacheScope != "private" || r.TTLMs == nil || *r.TTLMs != 0 || len(r.Tools) != 7 {
			t.Errorf("result = %+v", r)
		}
		info, _ := r.Meta["io.modelcontextprotocol/serverInfo"].(map[string]any)
		if info["name"] != "haruspex" || info["version"] != "1.0.0" {
			t.Errorf("serverInfo = %v", r.Meta)
		}
	})
	t.Run("a bare tools/call needs no initialize", func(t *testing.T) {
		msg := sseData(t, w.rpc(token, "tools/call", map[string]any{"name": "list_categories", "arguments": map[string]any{}}))
		result, _ := msg["result"].(map[string]any)
		if result["structuredContent"] == nil {
			t.Errorf("reply %v", msg)
		}
	})
	t.Run("an unknown tool is a JSON-RPC error, -32602 Tool <name> not found", func(t *testing.T) {
		wantRPCError(t, sseData(t, w.rpc(token, "tools/call", map[string]any{"name": "nope", "arguments": map[string]any{}})), -32602, "Tool nope not found")
	})
}
