// Captures the old /mcp server's wire behaviour: the server definition from
// lib/mcp/server.ts copied verbatim (schemas, titles, descriptions), tools
// stubbed, served through createMcpHandler exactly as app/mcp/route.ts does.
// It needs only the repository's installed node_modules; it makes no network
// call and touches no database.
//
//   node capture.mjs <repo root> tools   > ../tools.golden.json
//   node capture.mjs <repo root> all     (every traced request and answer)
//
// "tools" prints the tools/list result a site admin got over a 2025-11-25
// POST, which is ../tools.golden.json.
const root = process.argv[2];
const S = await import(`${root}/node_modules/@modelcontextprotocol/server/dist/index.mjs`);
const C = await import(`${root}/node_modules/@modelcontextprotocol/client/dist/index.mjs`);
const { z } = await import(`${root}/node_modules/zod/index.js`);
const { McpServer, requireScopes, createMcpHandler } = S;

const READ_SCOPE = "haruspex:read";
const WRITE_SCOPE = "haruspex:write";
const PROP_KINDS = ["binary", "one_of", "any_of"];
const readScope = requireScopes(READ_SCOPE);
const writeScope = requireScopes(WRITE_SCOPE);
const READ_ONLY = { readOnlyHint: true, openWorldHint: false };
const idOrName = z.union([z.number().int(), z.string().min(1)]);
const deadline = z.iso.datetime({ offset: true });
const named = z.object({ id: z.number().int(), name: z.string() });
const propStatus = z.enum(["open", "closed", "resolved", "voided"]);
const propResult = z.object({
  id: z.number().int(),
  text: z.string(),
  kind: z.enum(PROP_KINDS),
  options: z.array(z.object({ id: z.number().int(), text: z.string(), outcome: z.boolean().nullable(), your_probability: z.number().nullable() })),
  competition: named.nullable(),
  personal: z.boolean(),
  category: named.nullable(),
  forecasts_due_date: z.string().nullable(),
  resolution_due_date: z.string().nullable(),
  status: propStatus,
  resolution: z.boolean().nullable(),
});
const propDetail = propResult.extend({ notes: z.string().nullable(), resolution_notes: z.string().nullable(), your_forecast: z.number().nullable() });
const competitionResult = z.object({
  id: z.number().int(), name: z.string(), is_private: z.boolean(),
  status: z.enum(["upcoming", "forecasts-open", "forecasts-closed", "ended", "private"]),
  forecasts_open_date: z.string().nullable(), forecasts_close_date: z.string().nullable(), end_date: z.string().nullable(),
  your_role: z.enum(["admin", "forecaster"]).nullable(), can_add_props: z.boolean(),
});
const suggestionStatus = z.enum(["undecided", "accepted", "rejected"]);
const suggestionResult = z.object({
  id: z.number().int(), text: z.string(), notes: z.string().nullable(),
  suggested_by: z.object({ id: z.number().int(), name: z.string(), email: z.string() }),
  suggested_at: z.string(), status: suggestionStatus, decided_at: z.string().nullable(), decided_by: z.string().nullable(),
});
function toResult(outcome) {
  if (!outcome.ok) return { isError: true, content: [{ type: "text", text: outcome.error }] };
  return { structuredContent: outcome.data, content: [{ type: "text", text: outcome.summary }, { type: "text", text: JSON.stringify(outcome.data) }] };
}
function lacksWriteScope(ctx) {
  if (ctx.http?.authInfo?.scopes.includes(WRITE_SCOPE)) return null;
  return { isError: true, content: [{ type: "text", text: `This needs the ${WRITE_SCOPE} scope. Reconnect and grant it.` }] };
}
const prop = { id: 42, text: "Will it rain? <b>&", kind: "binary", options: [], competition: null, personal: true, category: null,
  forecasts_due_date: null, resolution_due_date: null, status: "open", resolution: null, notes: null, resolution_notes: null, your_forecast: 0.000001 };
const stub = {
  listCompetitionsTool: async () => ({ ok: true, data: { competitions: [] }, summary: "0 competition(s)" }),
  listCategoriesTool: async () => ({ ok: true, data: { categories: [{ id: 1, name: "Politics" }] }, summary: "1 category" }),
  listPropsTool: async (c, a) => ({ ok: true, data: { props: [], truncated: false }, summary: "0 prop(s) " + JSON.stringify(a) }),
  getPropTool: async (c, a) => a.prop_id === 9 ? { ok: false, error: "No prop 9 (or not one you can see)" } : { ok: true, data: prop, summary: "Prop 42 (open)" },
  createPropTool: async (c, a) => ({ ok: true, data: prop, summary: "Created prop 42 " + JSON.stringify(a) }),
  resolvePropTool: async () => ({ ok: true, data: prop, summary: "Resolved prop 42" }),
  listSuggestedPropsTool: async () => ({ ok: true, data: { suggestions: [], truncated: false }, summary: "0 undecided suggestion(s)" }),
};
function buildMcpServer(caller) {
  const server = new McpServer({ name: "haruspex", version: "1.0.0" });
  server.registerTool("list_competitions", { title: "List competitions", description: "List the forecasting competitions (seasons) you can see, with each one's status, deadlines, your role in it, and whether you can add props to it (can_add_props).", inputSchema: z.object({}), outputSchema: z.object({ competitions: z.array(competitionResult) }), annotations: READ_ONLY, scopeChallenge: readScope }, async () => toResult(await stub.listCompetitionsTool(caller, {})));
  server.registerTool("list_categories", { title: "List categories", description: "List the categories a prop can be filed under, by id and name.", inputSchema: z.object({}), outputSchema: z.object({ categories: z.array(named) }), annotations: READ_ONLY, scopeChallenge: readScope }, async () => toResult(await stub.listCategoriesTool(caller, {})));
  server.registerTool("list_props", { title: "List props", description: "List props (forecasting questions) you can see, newest first: those in one competition, or your personal props, or all of them. Filter by status (open for forecasts, closed awaiting resolution, resolved, or voided). truncated is true when more matched than limit (default 50).", inputSchema: z.object({ competition: idOrName.optional().describe("A competition id or name. Omit for every competition."), personal: z.boolean().optional().describe("true for only your personal props. Not with competition."), status: propStatus.optional(), limit: z.number().int().min(1).max(200).optional() }), outputSchema: z.object({ props: z.array(propResult), truncated: z.boolean() }), annotations: READ_ONLY, scopeChallenge: readScope }, async (args) => toResult(await stub.listPropsTool(caller, args)));
  server.registerTool("get_prop", { title: "Get a prop", description: "One prop in full: its options, deadlines, status, resolution and resolution notes (how it was settled, or why it was voided), notes, and your own forecast.", inputSchema: z.object({ prop_id: z.number().int() }), outputSchema: propDetail, annotations: READ_ONLY, scopeChallenge: readScope }, async (args) => toResult(await stub.getPropTool(caller, args)));
  server.registerTool("create_prop", { title: "Create a prop", description: "Create a prop: in a competition where you can add props (see can_add_props in list_competitions), or a personal prop of your own (personal: true). kind is binary (yes/no, the default), one_of (exactly one option comes true) or any_of (any number can); the choice kinds need options. Deadlines are ISO 8601 with a UTC offset (e.g. 2027-01-31T23:59:00-05:00). A prop in a private competition needs both forecasts_due_date and resolution_due_date; a public competition's props follow the competition's own dates and need a category. Text is at least 8 characters. notify_members emails the competition's members about the new prop.", inputSchema: z.object({ text: z.string().min(1), kind: z.enum(PROP_KINDS).optional(), options: z.array(z.string().min(1)).optional(), competition: idOrName.optional(), personal: z.boolean().optional(), category: idOrName.optional(), forecasts_due_date: deadline.optional(), resolution_due_date: deadline.optional(), notes: z.string().optional(), notify_members: z.boolean().optional() }), outputSchema: propDetail, annotations: { readOnlyHint: false, destructiveHint: false, idempotentHint: false, openWorldHint: false }, scopeChallenge: writeScope }, async (args, ctx) => lacksWriteScope(ctx) ?? toResult(await stub.createPropTool(caller, args)));
  server.registerTool("resolve_prop", { title: "Resolve a prop", description: "Record how a prop turned out: resolution (true/false) for a binary prop, or outcomes (one per option) for a choice prop. Pass voided: true instead, with neither, when the prop's own terms void it (a condition it depended on did not hold) or it cannot be answered; say why in notes. A voided prop is scored for nobody. A prop that is already resolved or voided is left alone unless overwrite is true.", inputSchema: z.object({ prop_id: z.number().int(), resolution: z.boolean().optional(), outcomes: z.array(z.object({ option_id: z.number().int(), outcome: z.boolean() })).optional(), voided: z.boolean().optional(), notes: z.string().optional(), overwrite: z.boolean().optional() }), outputSchema: propDetail, annotations: { readOnlyHint: false, destructiveHint: false, idempotentHint: false, openWorldHint: false }, scopeChallenge: writeScope }, async (args, ctx) => lacksWriteScope(ctx) ?? toResult(await stub.resolvePropTool(caller, args)));
  if (caller.is_admin) {
    server.registerTool("list_suggested_props", { title: "List suggested props", description: "Site admins only. List props readers have suggested, newest first, with who suggested each and any notes on how to settle it. By default only the undecided ones (the review queue); pass status to see accepted, rejected, or all. truncated is true when more matched than limit (default 50).", inputSchema: z.object({ status: z.enum(["undecided", "accepted", "rejected", "all"]).optional().describe("Which suggestions to list. Default: undecided."), limit: z.number().int().min(1).max(200).optional() }), outputSchema: z.object({ suggestions: z.array(suggestionResult), truncated: z.boolean() }), annotations: READ_ONLY, scopeChallenge: readScope }, async (args) => toResult(await stub.listSuggestedPropsTool(caller, args)));
  }
  return server;
}

const RESOURCE = "https://haruspex.fyi/mcp";
const METADATA = "https://haruspex.fyi/.well-known/oauth-protected-resource/mcp";
let current = { caller: { id: 7, is_admin: true }, scopes: [READ_SCOPE, WRITE_SCOPE] };
const handler = createMcpHandler((ctx) => buildMcpServer(ctx.authInfo.extra.caller), { legacy: "stateless", onerror: (e) => console.error("ONERROR", e) });
function authInfo() {
  return { token: "t", clientId: "c", scopes: current.scopes, expiresAt: Math.floor(Date.now() / 1000) + 300, resource: new URL(RESOURCE), resourceMetadataUrl: METADATA, extra: { caller: current.caller } };
}
const out = [];
async function trace(label, request) {
  const reqBody = request.method === "POST" ? await request.clone().text() : "";
  const res = await handler.fetch(request, { authInfo: authInfo() });
  const text = await res.text();
  out.push({ label, request: { method: request.method, headers: Object.fromEntries(request.headers), body: reqBody }, status: res.status, headers: Object.fromEntries(res.headers), body: text });
  return { res, text };
}
async function tracedFetch(input, init) {
  const request = new Request(input, init);
  const reqBody = request.method === "POST" ? await request.clone().text() : "";
  const res = await handler.fetch(request, { authInfo: authInfo() });
  const clone = res.clone();
  const text = await clone.text();
  out.push({ label: "client:" + currentLabel, request: { method: request.method, headers: Object.fromEntries(request.headers), body: reqBody }, status: res.status, headers: Object.fromEntries(res.headers), body: text });
  return res;
}
let currentLabel = "";
const legacyHeaders = { "Content-Type": "application/json", Accept: "application/json, text/event-stream", "MCP-Protocol-Version": "2025-11-25" };
const post = (body, headers = legacyHeaders) => new Request(RESOURCE, { method: "POST", headers, body: JSON.stringify(body) });

const mode = process.argv[3] ?? "all";
if (mode === "tools") {
  const { text } = await trace("legacy tools/list admin", post({ jsonrpc: "2.0", id: 2, method: "tools/list" }));
  const data = text.split("\n").find((l) => l.startsWith("data: ")).slice(6);
  console.log(JSON.stringify(JSON.parse(data).result, null, 2));
  process.exit(0);
}
if (mode === "all" || mode === "legacy") {
  await trace("legacy initialize", post({ jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: "2025-11-25", capabilities: {}, clientInfo: { name: "x", version: "1" } } }, { "Content-Type": "application/json", Accept: "application/json, text/event-stream" }));
  await trace("legacy initialize 2025-03-26", post({ jsonrpc: "2.0", id: 1, method: "initialize", params: { protocolVersion: "2025-03-26", capabilities: {}, clientInfo: { name: "x", version: "1" } } }, { "Content-Type": "application/json", Accept: "application/json, text/event-stream" }));
  await trace("legacy tools/list admin", post({ jsonrpc: "2.0", id: 2, method: "tools/list" }));
  await trace("legacy call list_categories", post({ jsonrpc: "2.0", id: 3, method: "tools/call", params: { name: "list_categories", arguments: {} } }));
  await trace("legacy call get_prop 42", post({ jsonrpc: "2.0", id: 3, method: "tools/call", params: { name: "get_prop", arguments: { prop_id: 42 } } }));
  await trace("legacy call get_prop 9", post({ jsonrpc: "2.0", id: 3, method: "tools/call", params: { name: "get_prop", arguments: { prop_id: 9 } } }));
  for (const [name, args] of [
    ["list_props", { limit: 0 }], ["list_props", { limit: 201 }], ["list_props", { limit: 2.5 }], ["list_props", { limit: "5" }],
    ["list_props", { competition: "" }], ["list_props", { competition: 1.5 }], ["list_props", { status: "bogus" }], ["list_props", { personal: "yes" }],
    ["list_props", { competition: "x", extra: 1 }], ["list_props", { competition: null }],
    ["get_prop", {}], ["get_prop", { prop_id: "3" }], ["get_prop", { prop_id: 1e300 }],
    ["create_prop", { text: "Will it rain?", personal: true, forecasts_due_date: "2027-01-31T23:59:00" }],
    ["create_prop", { text: "", personal: true }], ["create_prop", { personal: true }],
    ["create_prop", { text: "Will it rain?", personal: true, options: ["a", ""] }],
    ["create_prop", { text: "Will it rain?", personal: true, kind: "maybe" }],
    ["create_prop", { text: "Will it rain?", personal: true, forecasts_due_date: "2027-01-31T23:59:00-05:00", resolution_due_date: "2027-01-31T23:59:00Z" }],
    ["create_prop", { text: "Will it rain?", personal: true, forecasts_due_date: "2027-01-31T23:59:00.123456+05:30" }],
    ["create_prop", { text: "Will it rain?", personal: true, forecasts_due_date: "2027-01-31T23:59-05:00" }],
    ["create_prop", { text: "Will it rain?", personal: true, forecasts_due_date: "2027-01-31T23:59:00+0500" }],
    ["create_prop", { text: "Will it rain?", personal: true, forecasts_due_date: "2027-02-30T23:59:00Z" }],
    ["create_prop", { text: "Will it rain?", personal: true, forecasts_due_date: "2027-01-31t23:59:00z" }],
    ["create_prop", { text: "Will it rain?", personal: true, forecasts_due_date: "2027-01-31T23:59:00+05" }],
    ["resolve_prop", { prop_id: 1, outcomes: [{ option_id: 1 }] }],
    ["resolve_prop", { prop_id: 1, outcomes: [{ option_id: "x", outcome: true }], voided: 1 }],
    ["list_suggested_props", { status: "all", limit: 0 }],
  ]) {
    await trace(`legacy call ${name} ${JSON.stringify(args)}`, post({ jsonrpc: "2.0", id: 4, method: "tools/call", params: { name, arguments: args } }));
  }
  await trace("legacy call no arguments get_prop", post({ jsonrpc: "2.0", id: 4, method: "tools/call", params: { name: "get_prop" } }));
  await trace("legacy call no arguments list_categories", post({ jsonrpc: "2.0", id: 4, method: "tools/call", params: { name: "list_categories" } }));
  await trace("legacy call unknown tool", post({ jsonrpc: "2.0", id: 5, method: "tools/call", params: { name: "nope", arguments: {} } }));
  await trace("legacy GET", new Request(RESOURCE, { method: "GET", headers: { Accept: "text/event-stream", "MCP-Protocol-Version": "2025-11-25" } }));
  await trace("legacy DELETE", new Request(RESOURCE, { method: "DELETE", headers: { "MCP-Protocol-Version": "2025-11-25" } }));
  await trace("plain GET", new Request(RESOURCE, { method: "GET" }));
  await trace("plain DELETE", new Request(RESOURCE, { method: "DELETE" }));
  await trace("legacy ping", post({ jsonrpc: "2.0", id: 6, method: "ping" }));
  await trace("legacy notification initialized", post({ jsonrpc: "2.0", method: "notifications/initialized" }));
  await trace("legacy POST accept json only", post({ jsonrpc: "2.0", id: 2, method: "tools/list" }, { "Content-Type": "application/json", Accept: "application/json", "MCP-Protocol-Version": "2025-11-25" }));
  await trace("legacy POST unparseable", new Request(RESOURCE, { method: "POST", headers: legacyHeaders, body: "{nope" }));
  current = { caller: { id: 8, is_admin: false }, scopes: [READ_SCOPE] };
  await trace("legacy tools/list member read-only", post({ jsonrpc: "2.0", id: 2, method: "tools/list" }));
  await trace("legacy scope challenge create_prop", post({ jsonrpc: "2.0", id: 7, method: "tools/call", params: { name: "create_prop", arguments: { text: "Will it rain?", personal: true } } }));
  await trace("legacy scope challenge unknown tool", post({ jsonrpc: "2.0", id: 7, method: "tools/call", params: { name: "list_suggested_props", arguments: {} } }));
  current = { caller: { id: 8, is_admin: false }, scopes: [WRITE_SCOPE] };
  await trace("legacy scope challenge read tool", post({ jsonrpc: "2.0", id: 7, method: "tools/call", params: { name: "list_categories", arguments: {} } }));
}
if (mode === "all" || mode === "modern") {
  current = { caller: { id: 7, is_admin: true }, scopes: [READ_SCOPE, WRITE_SCOPE] };
  for (const m of ["modern", "legacy"]) {
    currentLabel = m;
    const client = new C.Client({ name: "route-test", version: "1.0.0" }, m === "modern" ? { versionNegotiation: { mode: { pin: "2026-07-28" } } } : {});
    await client.connect(new C.StreamableHTTPClientTransport(new URL(RESOURCE), { fetch: tracedFetch, onInsufficientScope: "throw" }));
    await client.listTools();
    await client.callTool({ name: "list_categories", arguments: {} });
    await client.callTool({ name: "list_props", arguments: { limit: 0 } }).catch((e) => out.push({ label: "thrown", e: String(e) }));
    await client.close();
  }
}
console.log(JSON.stringify(out, null, 2));
