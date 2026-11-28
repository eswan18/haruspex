package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"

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

// msgNeedsWriteScope is the write tools' own refusal of a token without
// haruspex:write: the backstop behind the HTTP scope challenge.
const msgNeedsWriteScope = "This needs the " + ops.ScopeWrite + " scope. Reconnect and grant it."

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
	server.AddReceivingMiddleware(oldToolBehaviour(defs))
	return server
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

// handler is one tool's tools/call handler: validate the arguments as the
// old SDK did, apply the write tools' scope backstop, run the tool, and
// shape the result.
func (t *tools) handler(d toolDef, claims auth.BearerClaims) mcpsdk.ToolHandler {
	return func(ctx context.Context, req *mcpsdk.CallToolRequest) (*mcpsdk.CallToolResult, error) {
		args, problem := validateArguments(d, req.Params.Arguments)
		if problem != "" {
			return errorResult("Input validation error: Invalid arguments for tool " + string(d.name) + ": " + problem), nil
		}
		// The old write tools checked the token themselves after validation,
		// in case the HTTP challenge was ever bypassed.
		if d.scope == ops.ScopeWrite && !claims.HasScope(ops.ScopeWrite) {
			return errorResult(msgNeedsWriteScope), nil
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
	var issues []issue
	d.input.check(v, true, nil, &issues)
	if len(issues) > 0 {
		return nil, formatIssues(issues)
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
func (h *Handler) scopeChallenge(caller *ops.Caller, claims auth.BearerClaims, body []byte) error {
	offered := toolsFor(caller, h.suggestions != nil)
	for _, req := range jsonRPCRequests(body) {
		if req.Method != "tools/call" {
			continue
		}
		var params struct {
			Name any `json:"name"`
		}
		if len(req.Params) == 0 || json.Unmarshal(req.Params, &params) != nil {
			continue
		}
		name, ok := params.Name.(string)
		if !ok {
			continue
		}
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

// rpcRequest is the part of a JSON-RPC request the scope check reads.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// jsonRPCRequests is every JSON-RPC request in a body, a single message or
// a batch. Notifications, responses and anything malformed are skipped, as
// the old SDK's request filter skipped them.
func jsonRPCRequests(body []byte) []rpcRequest {
	var batch []json.RawMessage
	if err := json.Unmarshal(body, &batch); err != nil {
		batch = []json.RawMessage{body}
	}
	var out []rpcRequest
	for _, m := range batch {
		var req rpcRequest
		if json.Unmarshal(m, &req) != nil || req.Method == "" || req.JSONRPC != "2.0" || !validRequestID(req.ID) {
			continue
		}
		out = append(out, req)
	}
	return out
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
