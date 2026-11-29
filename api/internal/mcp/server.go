package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/eswan18/haruspex/api/internal/auth"
	"github.com/eswan18/haruspex/api/internal/ops"
)

// serverName and serverVersion are the old server's identity
// (lib/mcp/server.ts: new McpServer({ name: "haruspex", version: "1.0.0" })).
const (
	serverName    = "haruspex"
	serverVersion = "1.0.0"
)

// needsScope is a tool's own refusal of a token without its scope. For
// haruspex:write it is the old write tools' backstop, word for word ("This
// needs the haruspex:write scope. Reconnect and grant it."). The old read
// tools had no backstop, so haruspex:read gets the same sentence with its
// own name.
func needsScope(scope string) string {
	return "This needs the " + scope + " scope. Reconnect and grant it."
}

// maxCallsPerRequest bounds the tools/call requests one HTTP request may
// make: the SDK serves JSON-RPC batches to 2025-03-26 and earlier clients,
// and without a bound a 4 MiB body holds tens of thousands of calls, each
// running its operations. ServeHTTP refuses a longer batch outright
// (batchTooLong); this counts the calls as the SDK dispatched them, which no
// difference between the two parsers can get round.
const maxCallsPerRequest = maxBatchMessages

// buildServer is the old buildMcpServer: a server for one request's caller,
// with the tools that caller is offered. No instructions, no resources, no
// prompts, and the only capability is tools.
func (h *Handler) buildServer(caller *ops.Caller, claims auth.BearerClaims) *mcpsdk.Server {
	server := mcpsdk.NewServer(&mcpsdk.Implementation{Name: serverName, Version: serverVersion}, &mcpsdk.ServerOptions{
		// Non-nil and empty: the SDK otherwise advertises logging. Adding
		// tools makes it advertise {"tools":{"listChanged":true}}, which is
		// what the old server advertised.
		Capabilities: &mcpsdk.ServerCapabilities{},
		Logger:       quietLogger(h.log),
		// Every list result is about this caller (an admin is offered one
		// more tool), so nothing may share it: "private", stale at once,
		// as the old server said. The Go SDK's default is "public".
		SetCacheable: func(_ context.Context, _ mcpsdk.Request, c *mcpsdk.Cacheable) {
			c.TTLMs = 0
			c.CacheScope = "private"
		},
	})
	defs := toolsFor(caller, h.suggestions != nil)
	t := &tools{h: h, caller: caller}
	for _, d := range defs {
		server.AddTool(d.sdkTool(), t.handler(d, claims))
	}
	server.AddReceivingMiddleware(callBudget(), oldToolBehaviour(defs))
	return server
}

// callBudget refuses every tools/call after the first maxCallsPerRequest of
// one server, which is one HTTP request's, as a JSON-RPC error. A refused
// call runs nothing.
func callBudget() mcpsdk.Middleware {
	var calls atomic.Int64
	return func(next mcpsdk.MethodHandler) mcpsdk.MethodHandler {
		return func(ctx context.Context, method string, req mcpsdk.Request) (mcpsdk.Result, error) {
			if method == "tools/call" && calls.Add(1) > maxCallsPerRequest {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidRequest, Message: fmt.Sprintf("Too many tool calls in one request: at most %d", maxCallsPerRequest)}
			}
			return next(ctx, method, req)
		}
	}
}

// oldToolBehaviour keeps two things the old SDK did that the Go SDK does
// differently: tools/list in registration order (the Go SDK sorts by name),
// and the JSON-RPC error -32602 "Tool <name> not found" for an unknown tool
// (the Go SDK words it `unknown tool "<name>"`).
func oldToolBehaviour(defs []toolDef) mcpsdk.Middleware {
	order := make([]string, len(defs))
	for i, d := range defs {
		order[i] = string(d.name)
	}
	return func(next mcpsdk.MethodHandler) mcpsdk.MethodHandler {
		return func(ctx context.Context, method string, req mcpsdk.Request) (mcpsdk.Result, error) {
			if method == "tools/call" {
				if call, ok := req.(*mcpsdk.CallToolRequest); ok && call.Params != nil && !slices.Contains(order, call.Params.Name) {
					return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("Tool %s not found", call.Params.Name)}
				}
			}
			result, err := next(ctx, method, req)
			if method == "tools/list" && err == nil {
				if list, ok := result.(*mcpsdk.ListToolsResult); ok {
					slices.SortStableFunc(list.Tools, func(a, b *mcpsdk.Tool) int {
						return slices.Index(order, a.Name) - slices.Index(order, b.Name)
					})
				}
			}
			return result, err
		}
	}
}

// handler is one tool's tools/call handler: refuse a token without the
// tool's scope, validate the arguments as the old SDK did, run the tool, and
// shape the result.
//
// The scope check here is the authority, for every tool, read and write
// alike, and it comes before validation and before any operation. The HTTP
// challenge in ServeHTTP reads the body with a parser of its own to give an
// ordinary request the 403 a client acts on; a body built so that the two
// parsers read it differently (names that differ only in case, data after
// the JSON value, a batch) could name one tool to the challenge and another
// to the SDK. So the challenge passes on whatever it cannot read with
// certainty, and this check refuses whatever the SDK actually dispatched.
//
// Deviation: the old write tools made this check after validation; it now
// comes first. A client sees the difference only when the challenge did not
// answer, which for a well-formed request it does.
func (t *tools) handler(d toolDef, claims auth.BearerClaims) mcpsdk.ToolHandler {
	return func(ctx context.Context, req *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		if !claims.HasScope(d.scope) {
			return errorResult(needsScope(d.scope)), nil
		}
		args, problem := validateArguments(d, req.Params.Arguments)
		if problem != "" {
			return errorResult("Input validation error: Invalid arguments for tool " + string(d.name) + ": " + problem), nil
		}
		return t.run(ctx, d.name, args).result()
	}
}

// validateArguments checks raw tools/call arguments against the tool's input
// schema and returns them decoded, or Zod's issue text. Absent or null
// arguments are an empty object (the old SDK validated args ?? {}).
func validateArguments(d toolDef, raw json.RawMessage) (map[string]any, string) {
	var v any = map[string]any{}
	if len(raw) > 0 {
		decoded, err := decodeJS(raw)
		if err != nil {
			// The SDK has already parsed the request, so this cannot happen
			// for a well-formed message.
			return nil, "Invalid input"
		}
		if decoded != nil {
			v = decoded
		}
	}
	var issues issueList
	d.input.check(v, true, nil, &issues)
	if len(issues.list) > 0 {
		return nil, formatIssues(issues.list)
	}
	return v.(map[string]any), ""
}

// errorResult is a tool error: isError with one text block.
func errorResult(text string) *mcpsdk.CallToolResult {
	return &mcpsdk.CallToolResult{IsError: true, Content: []mcpsdk.Content{&mcpsdk.TextContent{Text: text}}}
}

// scopeChallenge is the old SDK's per-tool scope check, made before any
// tool runs: a tools/call naming a tool this caller is offered, with a token
// that lacks that tool's scope, is refused as HTTP 403 insufficient_scope
// with a challenge naming the scope, the shape that makes a client ask for
// more. It applies both ways (a write-only token calling a read tool is
// refused too). A tool the caller is not offered is left for the server to
// call unknown; tools/list is never challenged.
//
// It is not what keeps a token to its scope: every tool checks that itself
// where it runs (tools.handler). This only gives the requests it can read
// with certainty (confidentToolCalls) the old 403, and passes everything
// else to the SDK, where that check refuses it.
func (h *Handler) scopeChallenge(caller *ops.Caller, claims auth.BearerClaims, body []byte) error {
	offered := toolsFor(caller, h.suggestions != nil)
	for _, name := range confidentToolCalls(body) {
		for _, d := range offered {
			if string(d.name) == name {
				if err := h.auth.RequireScope(claims, d.scope); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// confidentToolCalls is the names of the tools called by the JSON-RPC
// requests in body, a single message or a batch, leaving out every one that
// this parser and the SDK's could read differently. The SDK matches member
// names exactly and reads only the first JSON value; encoding/json matches
// names without regard to case and keeps the last of two duplicates. So:
//
//   - a body that is not valid UTF-8, or is not exactly one JSON value (data
//     after it), yields nothing at all;
//   - a message, or its params, with two member names equal but for case
//     (or not at all), a member name that is not ASCII, or a member read
//     here spelled in another case ("Method", "NAME") is left out;
//   - so is anything that is not a request (jsonrpc "2.0", a string or
//     integer id) for method "tools/call" with params naming a tool as a
//     string, as the old SDK's request filter left such messages out.
func confidentToolCalls(body []byte) []string {
	if !utf8.Valid(body) {
		return nil
	}
	var whole json.RawMessage
	if json.Unmarshal(body, &whole) != nil { // refuses data after the value too
		return nil
	}
	messages := []json.RawMessage{whole}
	if whole[0] == '[' {
		if json.Unmarshal(whole, &messages) != nil {
			return nil
		}
	}
	var names []string
	for _, m := range messages {
		if name, ok := confidentToolCall(m); ok {
			names = append(names, name)
		}
	}
	return names
}

// The members confidentToolCall reads, at each level.
var (
	requestMembers = []string{"jsonrpc", "id", "method", "params"}
	paramsMembers  = []string{"name"}
)

// confidentToolCall is the tool a tools/call request names, if the message
// is one and can be read only one way.
func confidentToolCall(raw json.RawMessage) (string, bool) {
	msg, ok := strictMembers(raw, requestMembers)
	if !ok {
		return "", false
	}
	if version, ok := jsonString(msg["jsonrpc"]); !ok || version != "2.0" {
		return "", false
	}
	if method, ok := jsonString(msg["method"]); !ok || method != "tools/call" {
		return "", false
	}
	var id any
	if raw, has := msg["id"]; !has || json.Unmarshal(raw, &id) != nil || !validRequestID(id) {
		return "", false
	}
	params, ok := strictMembers(msg["params"], paramsMembers)
	if !ok {
		return "", false
	}
	return jsonString(params["name"])
}

// strictMembers is a JSON object's members by their exact names. It reports
// false for anything else, and for an object another parser could read
// differently: two names equal but for case, a name that is not ASCII (so
// no Unicode case folding can come into it), or one of known spelled in
// another case.
func strictMembers(raw json.RawMessage, known []string) (map[string]json.RawMessage, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	members := map[string]json.RawMessage{}
	folded := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		name, ok := tok.(string)
		if !ok || !isASCII(name) {
			return nil, false
		}
		lower := strings.ToLower(name)
		if folded[lower] || (lower != name && slices.Contains(known, lower)) {
			return nil, false
		}
		folded[lower] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, false
		}
		members[name] = value
	}
	return members, true
}

// jsonString is raw decoded as a JSON string; false for anything else,
// null and an absent member included.
func jsonString(raw json.RawMessage) (string, bool) {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// validRequestID is the old SDK's RequestId: a string or an integer.
func validRequestID(id any) bool {
	switch x := id.(type) {
	case string:
		return true
	case float64:
		return x == math.Trunc(x) && !math.IsInf(x, 0)
	}
	return false
}
