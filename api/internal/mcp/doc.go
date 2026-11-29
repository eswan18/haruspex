// Package mcp is the MCP server at /mcp and its RFC 9728 metadata at
// /.well-known/oauth-protected-resource/mcp: agents (Claude and others) read
// and write props through it as the signed-in reader.
//
// It replaces lib/mcp and app/mcp of the Next.js app, and everything an
// agent can observe is kept: the gate's HTTP answers, the server's name and
// capabilities, the seven tools' names, titles, descriptions, schemas and
// annotations, their validation messages, their outputs and their error
// texts. docs/rewrite/notes/mcp.md lists the few differences the Go SDK
// forces, and the quirks kept on purpose.
//
// Shape of a request:
//
//  1. The bearer gate (auth.Service.AuthenticateBearer): 401, 403 or 503
//     with the old bodies, before anything else.
//  2. For a tools/call, the per-tool scope challenge: HTTP 403
//     insufficient_scope naming the scope the tool needs.
//  3. The Go SDK, stateless, with a server built for this caller: the six
//     tools, and list_suggested_props as well for a site admin.
//  4. A tool validates its arguments as Zod did, re-checks the write scope
//     (write tools), calls ops in the caller's view (the member view for
//     every bearer caller), and returns structured content plus two text
//     blocks: a summary and the same data as JSON.
//
// Nothing here logs or returns a token.
package mcp
