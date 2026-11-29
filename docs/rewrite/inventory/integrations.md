# Inventory: MCP server, notifications, email, unsubscribe, feature flags, bug reports

Scope: `lib/mcp/**`, `app/mcp/**`, `app/.well-known/**`, `lib/core/**` (as the tools call it),
`lib/notifications/**`, `lib/pubsub/**`, `lib/announcement.ts`, `lib/manual-email.ts`,
`lib/email-markdown.ts`, `app/unsubscribe/**`, `app/api/unsubscribe/**`, `app/admin/announcements/**`,
`app/admin/users/[userId]/email/**`, feature flags, `components/bug-report/**`, and the tests beside them.
All paths are relative to the haruspex repo root unless prefixed `comms/`. Line numbers are as of branch
`go-rewrite`. This describes what exists; it proposes nothing.

---

## 1. Summary (30 lines) and traps

1. `/mcp` is an MCP server over streamable HTTP, built per request with `@modelcontextprotocol/server` 2.4.0. No sessions, no cookies.
2. Every request (POST, GET, DELETE) passes a bearer-token gate (`lib/mcp/auth.ts`) before the SDK sees it.
3. The token is identity's RFC 9068 access token: ES256, `typ` `at+jwt`, `iss` == `IDP_PUBLIC_URL`, `aud` contains `MCP_RESOURCE_URL`, claims `exp iat sub client_id` required.
4. Keys come from `${IDP_BASE_URL}/.well-known/jwks.json` (the in-cluster URL), not from the public issuer URL.
5. Gate outcomes: 401 (no/bad token), 403 (no haruspex scope; unknown user; deactivated user), 503 (unconfigured; JWKS unreachable). Bodies/headers are exact, section 2.3.
6. The MCP path never creates a user: `sub` must already be `users.idp_user_id` (the reader signed in to the website once).
7. Two scopes: `haruspex:read`, `haruspex:write`. Per-tool scope is enforced as HTTP 403 `insufficient_scope` (step-up) and again inside the write tools.
8. Six tools for everyone, a seventh (`list_suggested_props`) registered only when the caller is a site admin.
9. Tools use the "member" view: own personal props only, private competitions only where a member, even for site admins. The web uses the "rls" view.
10. Tool results carry `structuredContent` plus two text blocks: a summary line and the same data as JSON.
11. Protected-resource metadata (RFC 9728) is served at `/.well-known/oauth-protected-resource/mcp`, hand-built so issuer/resource are byte-exact.
12. Haruspex sends no mail. It publishes one JSON event per recipient to Pub/Sub topic `PUBSUB_TOPIC`; the `comms` service renders and sends.
13. Four event types: `competition.member_added`, `competition.prop_added`, `admin.announcement` (all optional, default on), `admin.manual_email` (always sent).
14. Preference filtering happens in haruspex at publish time via `notificationEnabled()` (SQL `coalesce(row, default)`); comms knows nothing about preferences.
15. `notification_preferences` has a row only where a reader chose. No row = registry default. Changing a default moves the undecided.
16. Pub/Sub message = JSON body only. No attributes, no ordering key. `correlation_id` is always present in the body (minted if absent).
17. Publish failure never fails the member-add or the prop-create (fire-and-forget); it does fail the one-to-one email; the announcement counts failures.
18. There is no local stub for Pub/Sub: with `GCP_PROJECT_ID`/`PUBSUB_TOPIC` unset `publishEvent` rejects.
19. Two admin-written emails: announcement (all active users with an address who have not opted out) and one-to-one. Both markdown, subject <=200, body <=10,000.
20. Markdown preview: `marked` with `{gfm: true, breaks: true}`, raw HTML escaped, only http/https/mailto links, images become alt text. comms renders from the same lexer.
21. Unsubscribe token: `<userId>:<type>:<hex HMAC-SHA256>` keyed by `JWT_SECRET`, no expiry, one reader and one type.
22. `GET /unsubscribe?t=` only asks (page). `POST /api/unsubscribe?t=` acts (RFC 8058 one-click, or the page's form).
23. comms adds `List-Unsubscribe: <post url>` and `List-Unsubscribe-Post: List-Unsubscribe=One-Click` when the event carries `unsubscribe_post_url`.
24. Feature flags: table `feature_flags(name, user_id NULL = default, enabled)`; a user row beats the default row; no row = off.
25. Only one flag name is in use: `personal-props`.
26. `GET /api/feature-flags/<name>` returns bare JSON `true`/`false`, always 200, `false` for signed-out or on any error.
27. Admin flag operations: list, create row, set enabled. No delete, no rename.
28. Bug reports are not stored in haruspex: the navbar dialog calls Sentry `sendFeedback` (message, name, email, url, tag `user_id`, replay attached).
29. `/mcp`, `/.well-known/oauth-protected-resource`, `/unsubscribe`, `/api/unsubscribe`, `/monitoring` are public routes in `proxy.ts:13-34`; without that the login redirect breaks each of them.
30. Web session validation separately refuses a token whose `aud` contains `MCP_RESOURCE_URL` (`lib/idp/client.ts:236-250`), so an MCP token cannot be replayed as a session cookie.

### Traps

- **Status codes are behaviour, not decoration.** Claude starts sign-in only on a real HTTP 401 and asks for more scope only on HTTP 403 with `error="insufficient_scope"` (`lib/mcp/auth.ts:18-21`). A JWKS outage must be 503, never 401 (`lib/mcp/auth.ts:202-214`). Missing-token 401 must carry no `error` in header or body (`lib/mcp/auth.ts:181-191`).
- **`resource` and issuer are compared as strings.** Do not normalise (no trailing slash added/removed) anywhere: metadata, `aud`, `iss` (`app/.well-known/oauth-protected-resource/mcp/route.ts:10-14`).
- **JWKS URL host differs from the issuer.** Keys from `IDP_BASE_URL`, `iss` checked against `IDP_PUBLIC_URL` (`lib/idp/client.ts:197`, `lib/mcp/config.ts:23`).
- **Tool descriptions and field names are an API.** Agents read them; copy verbatim (section 2.6).
- **Member view applies to site admins too**, and `resolve_prop` re-reads in the member view first so an admin cannot settle another reader's personal prop through MCP (`lib/mcp/tools.ts:376-379`).
- **`notify_members` defaults to false over MCP but the web form defaults it to true** (`lib/mcp/tools.ts:352`, `components/forms/new-prop-form.tsx:137`).
- **One event per recipient.** comms nacks a whole message if one send fails; a multi-recipient event re-mails earlier targets.
- **A new `event_type` must reach comms prod before haruspex publishes it**; comms acks and drops unknown types (`comms/src/handler.ts:116-122`).
- **Defaults are pinned by `lib/notifications/types.test.ts:22-35`.** Changing one needs a migration writing the old value for every user without a row.
- **The page must never act on GET.** Mail scanners follow links.
- **The token has no expiry and the only revocation is rotating `JWT_SECRET`**, which is also the impersonation-token key.
- **`unsubscribe_post_url` must never be printed in the mail body**; only `unsubscribe_url` is.
- **Markdown must match comms exactly**; the two currently use different `marked` major versions (section 8, Q12).
- **`lib/core` must never be exposed as callable-from-browser endpoints** (in Next terms: never `"use server"`).

---

## 2. MCP

### 2.1 SDK and versions

- `@modelcontextprotocol/server` `^2.4.0` (installed 2.4.0), `package.json:25`. Test-only: `@modelcontextprotocol/client` `^2.4.0` (`package.json:65`).
- `jose` `^6.2.18` (installed 6.2.18) for JWT verification, `package.json:44`.
- `zod` `^4.6.7` for tool schemas, `package.json:60`.
- The SDK serves protocol revision `2026-07-28` natively ("modern", per-request envelope) and falls back to stateless serving for 2025-era ("legacy") traffic. Legacy revisions the installed SDK lists: `2025-11-25`, `2025-06-18`, `2025-03-26`, `2024-11-05`, `2024-10-07` (`node_modules/@modelcontextprotocol/core/dist/schemas-*.mjs:4-12`).

### 2.2 Transport and route (`app/mcp/route.ts`)

- Route `/mcp`. `export const dynamic = "force-dynamic"`, `runtime = "nodejs"` (`app/mcp/route.ts:11-12`).
- Exports `POST`, `GET`, `DELETE`, all the same function `serve` (`app/mcp/route.ts:37-45`). Other methods are not exported (framework 405).
- `serve`: `authenticate(request)`; if it returned a `Response`, return it; otherwise `handler.fetch(request, { authInfo })` (`app/mcp/route.ts:37-41`). So GET and DELETE without a token also answer 401 (`app/mcp/route.test.ts:158-163`).
- Handler: `createMcpHandler((ctx) => buildMcpServer(callerFor(ctx)), { legacy: "stateless", onerror: (error) => logger.error("MCP request failed", error) })` (`app/mcp/route.ts:32-35`).
  - A **fresh `McpServer` is built per request** for the verified caller; the caller is carried in `authInfo.extra.caller` and read back by `callerFor` (`app/mcp/route.ts:24-30`), which throws `"MCP request reached the server unauthenticated"` if absent (unreachable behind the gate).
  - **Statelessness**: no session id is generated or required (the legacy leg constructs its transport with `sessionIdGenerator: undefined`). No `Mcp-Session-Id` is issued. Nothing persists between requests.
  - Legacy leg: only POST is served; a legacy-classified GET or DELETE is answered HTTP 405, header `Allow: POST`, body `{"jsonrpc":"2.0","error":{"code":-32000,"message":"Method not allowed."},"id":null}` (SDK `createLegacyStatelessFallback`, `node_modules/@modelcontextprotocol/server/dist/index.mjs:806-818,854`).
  - A bare legacy `tools/call` POST with no prior `initialize` works (`app/mcp/route.test.ts:106-124,278-321`). Headers the test sends: `Content-Type: application/json`, `Accept: application/json, text/event-stream`, `MCP-Protocol-Version: 2025-11-25`.
  - Modern leg response mode is the SDK default `auto`: a single JSON body unless the handler emits a related message first, then SSE (no tool here does). SDK defaults also apply: 4 MiB request body bound answered 413, SSE keepalive 15 s (`createMcpHandler-*.d.mts:282-323`).
- No impersonation and no active-day record on MCP calls (`app/mcp/route.ts:20-21`, `lib/mcp/auth.ts:30`).
- `proxy.ts:29-33` lists `/mcp` and `/.well-known/oauth-protected-resource` as public (prefix match `route` or `route + "/"`, `proxy.ts:56-60`), so the cookie proxy does not redirect them to `/login`.

### 2.3 The request gate (`lib/mcp/auth.ts`)

Configuration (`lib/mcp/config.ts`):

- `READ_SCOPE = "haruspex:read"`, `WRITE_SCOPE = "haruspex:write"`, `SCOPES = [READ_SCOPE, WRITE_SCOPE]` (`lib/mcp/config.ts:4-6`).
- `mcpConfig()` reads `MCP_RESOURCE_URL` and `IDP_PUBLIC_URL`, each `.trim()`med; returns `null` if either is empty. Otherwise `{ resource, issuer, metadataUrl }` where `metadataUrl = getOAuthProtectedResourceMetadataUrl(new URL(resource))` (`lib/mcp/config.ts:21-30`): same origin, path `/.well-known/oauth-protected-resource` + the resource path with a trailing slash stripped, hash cleared. For `https://haruspex.fyi/mcp` it is `https://haruspex.fyi/.well-known/oauth-protected-resource/mcp` (`lib/mcp/auth.test.ts:18-22,348-353`).
- Deployed values: prod `MCP_RESOURCE_URL=https://haruspex.fyi/mcp`, `IDP_PUBLIC_URL=https://identity.ethanswan.com`, `IDP_BASE_URL=http://identity.identity-prod.svc.cluster.local` (`k8s/haruspex-prod/configmap-env.yaml:9-11`); staging `https://staging.haruspex.fyi/mcp`, `https://identity-staging.tailc06f30.ts.net`, `http://identity.identity-staging.svc.cluster.local` (`k8s/haruspex-staging/configmap-env.yaml:9-11`).

`authenticate(request, deps)` steps, in this order (`lib/mcp/auth.ts:170-270`):

1. **Config.** `mcpConfig()` null -> **503**, body `{"error":"unavailable","error_description":"MCP is not configured here"}`, no extra headers (`:174-177`, `refuse` at `:163-165`).
2. **Bearer extraction.** `Authorization` header matched against `/^Bearer\s+(\S+)\s*$/i` (`:156-161`). No header, or a non-Bearer scheme, or no match -> **401**, body `{"error_description":"Sign in required"}` (deliberately no `error` key), header exactly
   `WWW-Authenticate: Bearer resource_metadata="<metadataUrl>", scope="haruspex:read haruspex:write"` (`:179-192`; asserted `lib/mcp/auth.test.ts:205-213`, `app/mcp/route.test.ts:153-155`).
3. **Token verification** `verifyAccessToken(token, config, keys)` (`:85-129`):
   - `jose.jwtVerify(token, keys, { issuer: config.issuer, audience: config.resource, algorithms: ["ES256"], typ: "at+jwt", requiredClaims: ["exp", "iat", "sub", "client_id"] })` (`:92-98`).
   - `typ` comparison is jose's: case-insensitive and `application/at+jwt` == `at+jwt` (`:77-79`; test `:94-97`). A missing `typ` (an ID token) or `typ: JWT` is refused (`lib/mcp/auth.test.ts:124-136`).
   - `aud` may be a string or an array; it must contain the resource exactly (`lib/mcp/auth.test.ts:99-113`).
   - `exp` enforced by jose with its default zero clock tolerance. HS256 refused (`:159`).
   - After verification: `sub` must be a non-empty string, `client_id` a non-empty string, else `InvalidTokenError("sub is missing")` / `("client_id is missing")` (`:116-122`).
   - Scopes: `scope` claim, if a string, split on `/\s+/` with empties removed; any other type -> `[]` (`:126`).
   - Returns `{ sub, clientId, scopes, expiresAt: exp }`.
   - **Keys**: `getJWKS()` from `lib/idp/client.ts:191-202`: `jose.createRemoteJWKSet(new URL("/.well-known/jwks.json", IDP_BASE_URL))`, the set object cached in module memory for 1 hour (jose applies its own fetch caching/cooldown on top).
   - **Error classification** (`:99-115`): a `JOSEError` whose `code` is **not** in `{"ERR_JWKS_TIMEOUT","ERR_JOSE_GENERIC","ERR_JWKS_INVALID"}` (`:62-66`) is a verdict on the token -> `InvalidTokenError("<code>: <message>")`. A `JOSEError` with one of those three codes, or any non-jose throw (a network `TypeError`), -> `IdentityUnavailableError`. `ERR_JWKS_NO_MATCHING_KEY` (unknown `kid`) is therefore a 401, not a 503 (`lib/mcp/auth.test.ts:407-415`).
   - `IdentityUnavailableError` -> **503**, header `Retry-After: 30`, no `WWW-Authenticate`, body `{"error":"temporarily_unavailable","error_description":"The sign-in service (identity) is unreachable. Retry shortly."}`; logged `logger.error("MCP could not fetch identity's keys", e)` (`:202-214`).
   - `InvalidTokenError` -> **401** via SDK `bearerAuthChallengeResponse(new OAuthError(InvalidToken, "Token not accepted"), { requiredScopes: ["haruspex:read","haruspex:write"], resourceMetadataUrl })` (`:216-220`). Body `{"error":"invalid_token","error_description":"Token not accepted"}`. Header (SDK formatter, `node_modules/@modelcontextprotocol/server/dist/mcp-oHn3ureC.mjs:322-327`):
     `WWW-Authenticate: Bearer error="invalid_token", error_description="Token not accepted", scope="haruspex:read haruspex:write", resource_metadata="<metadataUrl>"`. The reason is logged (`logger.info("MCP token refused", { reason })`) and never echoed; the token never appears in header or body (`lib/mcp/auth.test.ts:228-245`).
   - Any other exception is rethrown (framework 500) (`:215`).
4. **Scope floor.** If the token has neither `haruspex:read` nor `haruspex:write` -> **403**, body `{"error":"insufficient_scope","error_description":"This needs haruspex:read or haruspex:write"}`, header
   `WWW-Authenticate: Bearer error="insufficient_scope", error_description="This needs haruspex:read or haruspex:write", scope="haruspex:read", resource_metadata="<metadataUrl>"` (`:223-231`; note `scope` advertises only read).
5. **User lookup ("must have signed in once").** `findUserBySub(sub)`: `select * from v_users where idp_user_id = <sub>` first row, on the plain `db` connection (`:132-140`). Not found -> **403**, body `{"error":"access_denied","error_description":"No haruspex account for this sign-in yet. Sign in at <base> once, then reconnect."}`, no `WWW-Authenticate`; `<base>` = `process.env.APP_BASE_URL || new URL(request.url).origin` (`:233-245`; tests `:262-299`). Logged at warn with `idpUserId`, `clientId`. Users are never created here.
6. **Deactivated.** `caller.deactivated_at` truthy -> **403**, body `{"error":"access_denied","error_description":"This haruspex account is deactivated."}` (`:246-256`).
7. **Success**: `{ caller, authInfo: { token, clientId, scopes, expiresAt, resource: new URL(config.resource), resourceMetadataUrl: config.metadataUrl, extra: { caller } } }` (`:258-269`).

Order matters: the scope floor (4) is checked before the user lookup (5), so an unknown user with no scope sees 403 `insufficient_scope`, not the sign-in-once message.

All refusals are `Response.json(...)` (content type `application/json`).

**Per-tool scope challenge (after the gate, inside the SDK).** Each tool registers `scopeChallenge: requireScopes(<scope>)` (`lib/mcp/server.ts:38-39`). For a `tools/call` naming a tool whose required scope the token lacks, the SDK answers **HTTP 403 before the tool runs**: body `{"error":"insufficient_scope","error_description":"Insufficient scope"}`, header `WWW-Authenticate: Bearer error="insufficient_scope", error_description="Insufficient scope", scope="<the tool's scope>", resource_metadata="<metadataUrl>"` (SDK `requireScopes`/`createScopeChallengeResponse`, `mcp-oHn3ureC.mjs:571-613`; asserted `app/mcp/route.test.ts:254-298`). This applies both ways: a write-only token calling a read tool gets 403 with `scope="haruspex:read"` (`app/mcp/route.test.ts:290-297`). `tools/list` is not challenged: a read-only token still lists the write tools (`app/mcp/route.test.ts:171-207`).

**Backstop inside the write tools.** `lacksWriteScope(ctx)`: if `ctx.http?.authInfo?.scopes` does not include `haruspex:write`, return a tool error result `{ isError: true, content: [{ type: "text", text: "This needs the haruspex:write scope. Reconnect and grant it." }] }` and do not call the tool (`lib/mcp/server.ts:154-166,267-268,298-299`; `lib/mcp/server.test.ts:33-53`).

Revocation: tokens are verified locally and never introspected, so revoking a grant takes effect only when the access token expires (`README.md:154-155`).

### 2.4 Protected-resource metadata

`GET /.well-known/oauth-protected-resource/mcp` (`app/.well-known/oauth-protected-resource/mcp/route.ts`), `force-dynamic`, `nodejs`. Unauthenticated.

- Unconfigured (`mcpConfig()` null): **404** `{"error":"not_found"}` (`:18-20`).
- Otherwise **200**, exactly (`:21-27`; asserted `route.test.ts:17-23`):

```json
{
  "resource": "<MCP_RESOURCE_URL as configured>",
  "authorization_servers": ["<IDP_PUBLIC_URL as configured>"],
  "scopes_supported": ["haruspex:read", "haruspex:write"],
  "bearer_methods_supported": ["header"],
  "resource_name": "Haruspex"
}
```

Prod instance: `resource` `https://haruspex.fyi/mcp`, `authorization_servers` `["https://identity.ethanswan.com"]`. Values are passed through with no normalisation (`route.test.ts:26-34`: `http://localhost:8080` stays without a trailing slash). Built by hand because the SDK builder rejects a plain-http issuer off localhost and omits `bearer_methods_supported` (`:10-14`).

Identity-side registration the deployment depends on (`README.md:135-141`): resource URIs `https://haruspex.fyi/mcp` ("Haruspex") and `https://staging.haruspex.fyi/mcp` ("Haruspex (staging)"), scopes `haruspex:read=Read competitions and props`, `haruspex:write=Add and resolve props`, `--dynamic-clients`, in both identity databases.

### 2.5 Server identity, capabilities, result mapping

- `new McpServer({ name: "haruspex", version: "1.0.0" })` (`lib/mcp/server.ts:169`). No `instructions`, no resources, no prompts.
- Capabilities: only tools are registered, so the SDK advertises `tools` with `listChanged: true` (SDK default, `mcp-oHn3ureC.mjs:1588`). Nothing else.
- Read-tool annotations: `{ readOnlyHint: true, openWorldHint: false }` (`lib/mcp/server.ts:41`). Write-tool annotations: `{ readOnlyHint: false, destructiveHint: false, idempotentHint: false, openWorldHint: false }` (`:259-264,290-295`).
- `toResult` (`lib/mcp/server.ts:135-152`):
  - failure -> `{ isError: true, content: [{ type: "text", text: <error> }] }`;
  - success -> `{ structuredContent: <data>, content: [{ type: "text", text: <summary> }, { type: "text", text: JSON.stringify(<data>) }] }` (asserted `app/mcp/route.test.ts:210-234`).
- SDK-level behaviour the tools rely on (`mcp-oHn3ureC.mjs:1603-1655`): unknown tool -> JSON-RPC error InvalidParams `Tool <name> not found`; **input-schema failure -> a tool error result** (`isError: true`, text `Input validation error: Invalid arguments for tool <name>: ...`) and the tool body does not run; a success result that does not match its output schema -> tool error `Output validation error: ...`. Error results skip output validation.
- The output schemas restate the TypeScript result types and a compile-time check keeps them equal (`lib/mcp/server.ts:118-131`).

Shared schemas (`lib/mcp/server.ts:45-116`), verbatim:

```ts
const idOrName = z.union([z.number().int(), z.string().min(1)]);
const deadline = z.iso.datetime({ offset: true });
const named = z.object({ id: z.number().int(), name: z.string() });
const propStatus = z.enum(["open", "closed", "resolved", "voided"]);

const propResult = z.object({
  id: z.number().int(),
  text: z.string(),
  kind: z.enum(PROP_KINDS),               // ["binary", "one_of", "any_of"] (lib/prop-kind.ts:13)
  options: z.array(z.object({
    id: z.number().int(),
    text: z.string(),
    outcome: z.boolean().nullable(),
    your_probability: z.number().nullable(),
  })),
  competition: named.nullable(),
  personal: z.boolean(),
  category: named.nullable(),
  forecasts_due_date: z.string().nullable(),
  resolution_due_date: z.string().nullable(),
  status: propStatus,
  resolution: z.boolean().nullable(),
});

const propDetail = propResult.extend({
  notes: z.string().nullable(),
  resolution_notes: z.string().nullable(),
  your_forecast: z.number().nullable(),
});

const competitionResult = z.object({
  id: z.number().int(),
  name: z.string(),
  is_private: z.boolean(),
  status: z.enum(["upcoming", "forecasts-open", "forecasts-closed", "ended", "private"]),
  forecasts_open_date: z.string().nullable(),
  forecasts_close_date: z.string().nullable(),
  end_date: z.string().nullable(),
  your_role: z.enum(["admin", "forecaster"]).nullable(),
  can_add_props: z.boolean(),
});

const suggestionStatus = z.enum(["undecided", "accepted", "rejected"]);
const suggestionResult = z.object({
  id: z.number().int(),
  text: z.string(),
  notes: z.string().nullable(),
  suggested_by: z.object({ id: z.number().int(), name: z.string(), email: z.string() }),
  suggested_at: z.string(),
  status: suggestionStatus,
  decided_at: z.string().nullable(),
  decided_by: z.string().nullable(),
});
```

`deadline` accepts an ISO 8601 date-time that carries `Z` or a numeric offset and rejects one with none (`app/mcp/route.test.ts:339-347` rejects `2027-01-31T23:59:00`; accepts `2027-01-31T23:59:00-05:00`). The exact grammar is Zod 4's `z.iso.datetime({ offset: true })`; reproduce that, not a looser parser.

All date strings in outputs are `Date.toISOString()` (UTC, millisecond precision, `Z`) or `null` (`lib/mcp/tools.ts:87-88`).

How output fields are derived (`lib/mcp/tools.ts:100-159`):

- Competition: `status` = `getCompetitionStatusFromObject` (`lib/competition-status.ts:21-45`): any of the three dates null -> `"private"`; else now < open -> `"upcoming"`; < close -> `"forecasts-open"`; < end -> `"forecasts-closed"`; else `"ended"`. `your_role` = caller's `competition_members.role` or null. `can_add_props` = `canCreateProps` (`lib/prop-write-access.ts:18-29`): private -> role is `admin`; public -> caller is a site admin.
- Prop: `id` `prop_id`; `text` `prop_text`; `kind` `prop_kind`; `options[]` `{ id: option_id, text, outcome, your_probability: user_forecast }` (empty when the row has no options attached); `competition` `{ id, name: competition_name ?? "" }` or null; `personal` = `prop_user_id !== null`; `category` `{ id, name: category_name ?? "" }` or null; `resolution` = the header boolean (null for choice props, voids, unresolved).
- Prop `status` (`lib/mcp/tools.ts:117-121` over `lib/prop-status.ts:47-116`): internal `open` -> `"open"`, `voided` -> `"voided"`, `unresolved` -> `"closed"`, `resolved-yes`/`resolved-no`/`resolved` -> `"resolved"`. Internal rule order: voided first; then a boolean resolution; then `resolution_id != null` (choice props); then no close date -> open; then close date passed -> unresolved; else open. Close date = the prop's own `forecasts_due_date` in a private competition, otherwise the competition's `forecasts_close_date`, falling back to the prop's own (personal props).
- Detail adds `notes` (`prop_notes`), `resolution_notes`, `your_forecast` (the caller's own `forecasts.forecast` for the prop as a number, null if none or a choice prop; `lib/core/props.ts:236-247`).

Name resolution for `competition` / `category` arguments (`lib/mcp/names.ts`):

- Candidates: for a competition, `listCompetitions(caller, { view: "member" })`; for a category, `listCategories(caller)` (all categories).
- A number: exact id match, else no-match error.
- A string: trimmed, lower-cased, compared with `name.toLowerCase()` for equality. Exactly one -> it. Several -> error `"<ref>" matches several <noun>s: <Name (id N), ...> — pass an id.` Zero and the string is all digits (`/^\d+$/`) -> tried as an id. Otherwise no-match (`:20-47`).
- No-match text: `No <noun> "<ref>", and none exist.` when the list is empty, else `No <noun> "<ref>". Did you mean: <Name (id N), ...>?` (`:57-64`). Candidate lists show at most 10, then `, …` (`:12,49-55`). `<noun>` is `competition` or `category`.

### 2.6 Tools

Registered in this order (`lib/mcp/server.ts:171-327`). `caller` is the verified haruspex user. Every error below is returned as an `isError` tool result with that exact text unless stated.

#### `list_competitions`

- Title: `List competitions`
- Description (verbatim): `List the forecasting competitions (seasons) you can see, with each one's status, deadlines, your role in it, and whether you can add props to it (can_add_props).`
- Input: `z.object({})`.
- Output: `z.object({ competitions: z.array(competitionResult) })`.
- Scope: `haruspex:read`. Annotations: read-only. Not admin-only.
- Calls `listCompetitionsTool` -> `listCompetitions(caller, { view: "member" })` (`lib/mcp/tools.ts:177-190`, `lib/core/competitions.ts:28-108`). Query under `withRLS(caller.id)`: `competitions` ordered by `name DESC`, filtered to `is_private = false OR EXISTS(member row for caller)`; plus the caller's memberships.
- Summary: `<n> competition(s)`.
- Errors: `Failed to retrieve competitions`.

#### `list_categories`

- Title: `List categories`
- Description: `List the categories a prop can be filed under, by id and name.`
- Input: `z.object({})`.
- Output: `z.object({ categories: z.array(named) })`.
- Scope: `haruspex:read`. Read-only.
- Calls `listCategoriesTool` -> `listCategories(caller)`: `select * from categories` on the plain connection, no ordering (`lib/core/categories.ts:17-41`); mapped to `{ id, name }`.
- Summary: `<n> category` when n is 1, else `<n> categories` (`lib/mcp/tools.ts:203`).
- Errors: `Failed to fetch categories`.

#### `list_props`

- Title: `List props`
- Description: `List props (forecasting questions) you can see, newest first: those in one competition, or your personal props, or all of them. Filter by status (open for forecasts, closed awaiting resolution, resolved, or voided). truncated is true when more matched than limit (default 50).`
- Input (verbatim):

```ts
z.object({
  competition: idOrName
    .optional()
    .describe("A competition id or name. Omit for every competition."),
  personal: z
    .boolean()
    .optional()
    .describe("true for only your personal props. Not with competition."),
  status: propStatus.optional(),
  limit: z.number().int().min(1).max(200).optional(),
})
```

- Output: `z.object({ props: z.array(propResult), truncated: z.boolean() })`.
- Scope: `haruspex:read`. Read-only.
- Behaviour (`lib/mcp/tools.ts:207-255`):
  1. `competition` given and `personal` truthy -> error `Pass either competition or personal: true, not both. Personal props belong to no competition.`
  2. `limit` = `min(max(floor(limit ?? 50), 1), 200)`. (The schema already rejects 0, 201, 2.5; `app/mcp/route.test.ts:333-337`.)
  3. `competition` given -> resolve by id or name (member view); failure returns the resolver's text. `personal` true -> competition filter `null` (no competition) and owner filter `caller.id`. Neither -> no filter.
  4. `listProps(caller, { competitionId, userId, view: "member" })` (`lib/core/props.ts:92-188`): `v_props` under RLS as the caller, plus the member filter (2.7).
  5. Map each row to `propResult`, filter by `status` if given (computed at call time), sort by `id` descending, take `limit`. `truncated` = more matched than `limit`.
- Summary: truncated -> `<n> props (newest first); more exist, narrow the filter or raise limit`; else `<n> prop(s)`.
- Errors: `Failed to fetch props`.
- Note: `listProps` returns rows without options, so every item's `options` is `[]` here, including for choice props (section 8, Q1).

#### `get_prop`

- Title: `Get a prop`
- Description: `One prop in full: its options, deadlines, status, resolution and resolution notes (how it was settled, or why it was voided), notes, and your own forecast.`
- Input: `z.object({ prop_id: z.number().int() })`.
- Output: `propDetail`.
- Scope: `haruspex:read`. Read-only.
- Calls `getPropTool` -> `readPropDetail` -> `getProp(caller, propId, { view: "member", withUserForecast: true })` (`lib/mcp/tools.ts:164-175,257-268`; `lib/core/props.ts:196-268`). Options come from `attachOptions` (choice props only, ordered by `position`, each with the caller's own probability; `lib/attach-options.ts`).
- Summary: `Prop <id> (<status>)`.
- Errors: not found or not visible in the member view -> `No prop <id> (or not one you can see)` (`lib/mcp/tools.ts:161`); database failure -> `Failed to fetch prop`.

#### `create_prop`

- Title: `Create a prop`
- Description (verbatim): `Create a prop: in a competition where you can add props (see can_add_props in list_competitions), or a personal prop of your own (personal: true). kind is binary (yes/no, the default), one_of (exactly one option comes true) or any_of (any number can); the choice kinds need options. Deadlines are ISO 8601 with a UTC offset (e.g. 2027-01-31T23:59:00-05:00). A prop in a private competition needs both forecasts_due_date and resolution_due_date; a public competition's props follow the competition's own dates and need a category. Text is at least 8 characters. notify_members emails the competition's members about the new prop.`
- Input (verbatim; no per-field descriptions):

```ts
z.object({
  text: z.string().min(1),
  kind: z.enum(PROP_KINDS).optional(),
  options: z.array(z.string().min(1)).optional(),
  competition: idOrName.optional(),
  personal: z.boolean().optional(),
  category: idOrName.optional(),
  forecasts_due_date: deadline.optional(),
  resolution_due_date: deadline.optional(),
  notes: z.string().optional(),
  notify_members: z.boolean().optional(),
})
```

- Output: `propDetail` (the created prop re-read in the member view).
- Scope: `haruspex:write` (HTTP challenge plus the in-tool backstop). Annotations: not read-only, not destructive, not idempotent, closed world.
- Behaviour (`lib/mcp/tools.ts:284-363`), in order:
  1. Exactly one of `competition` / `personal: true`, else `Say where the prop goes: pass either competition (an id or name) or personal: true, not both and not neither.` (`personal: false` with no competition is "neither".)
  2. Competition resolved in the member view. If `can_add_props` is false: `You are not allowed to add props to "<name>": only its admins can. Use list_competitions to see where can_add_props is true, or pass personal: true.` for a private competition, or with `only site admins can add to a public season` for a public one.
  3. `category` resolved by id or name.
  4. Each deadline parsed with the platform date parser; unparseable -> `<field>: "<value>" is not a date. Use ISO 8601, e.g. 2027-01-31T23:59:00-05:00.` (`:270-282`; normally unreachable behind the schema).
  5. Row built: `text`, `kind ?? "binary"`, `category_id`, `competition_id` (or null), `user_id` = caller id when personal else null, `notes ?? null`, the two dates or null, `created_by_user_id` = caller id (`:337-347`).
  6. `createProp(caller, { prop, options, notifyMembers: notify_members === true })` (`lib/core/props.ts:556-813`).
  7. On success re-read with `readPropDetail`; summary `Created prop <id>`.
- Core rules (`lib/core/props.ts`):
  - Validation, collected per field (`:583-650`): `text` trimmed length < 8 -> `Proposition text must be at least 8 characters long`; no category and not personal and no competition -> `Category is required` (unreachable from this tool); **only when both dates are given**: forecasts date <= now -> `Forecast deadline must be in the future`; resolution date <= now -> `Resolution deadline must be in the future`; resolution <= forecasts -> `Resolution deadline must be after forecast deadline`; unknown kind -> `Unknown proposition type`; choice kinds: options (each trimmed) must pass `validateOptionLabels` (`lib/choice-forecast.ts:26-45`): `At least 2 options are required`, `At most 20 options are allowed`, `Options cannot be blank`, `Options must be at most 200 characters`, `Options must be unique`; binary with any option -> `Yes/no propositions do not have options`.
  - Personal prop: must be the caller's own and `featureEnabled(caller.id, "personal-props")`, else `You cannot create personal propositions` (`:652-666`).
  - Competition prop, inside one RLS transaction (`:668-753`): missing -> `Competition not found`; public competition without a category -> field error `category_id: Category is required for public competition props`; `canCreateProps` false -> `Only competition admins can create props`. Then insert `props`, and for choice kinds one `prop_options` row per option with `position` = index.
  - After commit (`:770-790`): for a competition prop, revalidate `/competitions/<id>`; if `notifyMembers` and `newPropAudience(competition)` is non-null (only a private, per-prop-scheduled competition -> `"members"`, `lib/competition-status.ts:96-102`), fire-and-forget `announcePropAdded` (section 3).
  - Failures: a thrown error whose message contains `duplicate` -> `A proposition with this text already exists`; otherwise `Failed to create proposition` (`:803-811`).
- Error mapping to the agent (`describeFailure`, `lib/mcp/tools.ts:91-98`): when the core returned field errors, the text is every `<field>: <message>` joined with `; ` (for example `text: Proposition text must be at least 8 characters long`, `lib/mcp/server.test.ts:55-76`); otherwise the core's error string.

#### `resolve_prop`

- Title: `Resolve a prop`
- Description (verbatim): `Record how a prop turned out: resolution (true/false) for a binary prop, or outcomes (one per option) for a choice prop. Pass voided: true instead, with neither, when the prop's own terms void it (a condition it depended on did not hold) or it cannot be answered; say why in notes. A voided prop is scored for nobody. A prop that is already resolved or voided is left alone unless overwrite is true.`
- Input (verbatim):

```ts
z.object({
  prop_id: z.number().int(),
  resolution: z.boolean().optional(),
  outcomes: z
    .array(z.object({ option_id: z.number().int(), outcome: z.boolean() }))
    .optional(),
  voided: z.boolean().optional(),
  notes: z.string().optional(),
  overwrite: z.boolean().optional(),
})
```

- Output: `propDetail`.
- Scope: `haruspex:write` (challenge plus backstop). Annotations as `create_prop`.
- Behaviour (`lib/mcp/tools.ts:365-407`):
  1. `readPropDetail` in the member view first; invisible -> `No prop <id> (or not one you can see)`. This is what stops a site admin reaching another reader's personal prop.
  2. `resolveProp(caller, { propId, resolution, outcomes: [{ optionId, outcome }], voided, notes, overwrite })` (`lib/core/props.ts:335-554`).
  3. On failure, if the core error contains `already has a resolution`, return `<core error>. Pass overwrite: true to replace it.`; otherwise the core error.
  4. Re-read; summary `Voided prop <id>` when `voided` is truthy, else `Resolved prop <id>`.
- Core rules: prop missing (under RLS) -> `Proposition not found`; not allowed (`canResolveProp`: site admin, or competition `admin`, or owner of the personal prop; `lib/prop-write-access.ts:40-56`) -> `Only the prop's owner, a competition admin or a site admin can resolve it`; `voided` with `resolution` or `outcomes` -> `A void carries no resolution or outcomes`; binary without `resolution` or with `outcomes` -> `Yes/no propositions resolve with a single true/false`; choice without `outcomes` or with `resolution` -> `Choice propositions resolve with an outcome per option`; choice outcome coverage errors joined with `; `: `Unknown option <id>`, `Option <id> appears more than once`, `Missing outcome for option <id>`, and for `one_of` `A pick-one prop must resolve with exactly one option true` (`lib/choice-forecast.ts:48-107`); already settled without `overwrite` -> `Proposition <id> already has a resolution`; database failure -> `Failed to resolve prop`.
  - Write: header `resolution` is the boolean for binary, null for choice and void; `voided` stored; `user_id` = caller on insert. On overwrite: when void-ness flips, notes become `notes ?? null` and `user_id` becomes the caller; when it does not flip, notes are updated only if supplied (an omitted `notes` leaves the old text) (`:462-482`). Choice: all `resolution_options` for the resolution deleted, then re-inserted unless voided.

#### `list_suggested_props` (site admins only)

- Registered only when `caller.is_admin` (`lib/mcp/server.ts:302-327`); other callers' `tools/list` never shows it and a call gets `Tool list_suggested_props not found` (`tests/integration/mcp-server.integration.test.ts:278`). The core refuses non-admins as well.
- Title: `List suggested props`
- Description (verbatim): `Site admins only. List props readers have suggested, newest first, with who suggested each and any notes on how to settle it. By default only the undecided ones (the review queue); pass status to see accepted, rejected, or all. truncated is true when more matched than limit (default 50).`
- Input (verbatim):

```ts
z.object({
  status: z
    .enum(["undecided", "accepted", "rejected", "all"])
    .optional()
    .describe("Which suggestions to list. Default: undecided."),
  limit: z.number().int().min(1).max(200).optional(),
})
```

- Output: `z.object({ suggestions: z.array(suggestionResult), truncated: z.boolean() })`.
- Scope: `haruspex:read` (no separate admin scope). Read-only.
- Calls `listSuggestedPropsTool` -> `listSuggestedProps(caller)`: `select * from v_suggested_props` under RLS (`lib/core/suggested-props.ts:19-60`). Mapping (`lib/mcp/tools.ts:414-450`): `id`; `text` = `prop_text`; `notes`; `suggested_by` `{ id: user_id, name: user_name, email: user_email }`; `suggested_at` = `created_at` ISO; `status` = stored status or `"undecided"` when null; `decided_at` ISO or null; `decided_by` = `decided_by_name` (a name string, or null). Filter by wanted status (default `undecided`; `all` = no filter), sort `suggested_at` descending then `id` descending, take `limit` (same clamp as `list_props`).
- Summary: `<n> <status> suggestion(s)` (for `all`: `<n> suggestion(s)`), with ` of <total>` appended when truncated.
- Errors: `Only admins can view suggested props`; `Failed to retrieve suggested props`.

### 2.7 The "member view" rule (`lib/core/views.ts`, `lib/core/props.ts:48-83`, `lib/core/competitions.ts:44-63`)

Two views of every core read:

- `"rls"` (the default; what server actions and admin pages use): whatever row-level security lets the caller read. For a site admin that includes other readers' personal props and private competitions they are not in.
- `"member"` (what every MCP tool passes): RLS **and additionally**
  - props: `(prop_user_id IS NULL OR prop_user_id = caller.id) AND (competition_id IS NULL OR competition_is_private = false OR caller has a competition_members row for it)`;
  - competitions: `is_private = false OR caller has a competition_members row`.
- With no caller (not reachable through MCP): only non-personal props / public competitions.

Consequences: a site admin's agent never lists, reads, or resolves another reader's personal prop or a private competition they have not joined, though the same admin can in the browser (`tests/integration/mcp-tools.integration.test.ts:191`). Writes are still decided by the same core checks as the web (`canCreateProps`, `canResolveProp`, the `personal-props` flag) plus RLS.

---

## 3. Notifications

### 3.1 Registry (`lib/notifications/types.ts:32-60`)

The keys are the `event_type` values published and the `notification_type` values stored.

| event_type | optional (reader may turn off) | default | label | description |
|---|---|---|---|---|
| `competition.member_added` | yes | on | `Added to a competition` | `When someone adds you to a private competition.` |
| `competition.prop_added` | yes | on | `New props` | `When a prop is added to an open competition of yours.` |
| `admin.announcement` | yes | on | `Announcements` | `Occasional messages to everyone on Haruspex, like the yearly call for prop ideas.` |
| `admin.manual_email` | no (always sent; not on the account page; nothing may filter on it) | n/a | n/a | n/a |

Helpers: `OPTIONAL_NOTIFICATION_TYPES` (registry order, optional ones only); `isOptionalNotification(type)` (known and optional); `notificationDefault(type)` (`:71-89`). Defaults are pinned by `lib/notifications/types.test.ts:30-34`.

Per-type detail:

**`competition.member_added`**
- Trigger: server action `addCompetitionMemberById` (`lib/db_actions/competition-members.ts:499`), after the insert transaction commits; publish at `:613-643`.
- Condition: the competition `is_private` **and** the added user's `wants_email` (the `notificationEnabled("competition.member_added")` column read in the same transaction, `:550`). The preference is a column, not a filter, so an opted-out user is still added.
- Recipient: the added user only (`email`, `name`). The target must be active (`deactivated_at IS NULL`) to be added at all.
- Not triggered by: creating a private competition (the creator is inserted as `admin` directly, `lib/db_actions/competitions.ts:299-307`), role changes, removal.
- `data`: `{ competition_name, competition_id }`.
- `notify_link`: `${APP_BASE_URL}/competitions/<competitionId>`.
- `manage_link`: `${APP_BASE_URL}/account`.
- `correlation_id`: not supplied by the caller; `publishEvent` mints a random UUID.
- Unsubscribe links: yes, for (added user, `competition.member_added`).
- Fire-and-forget: the promise is not awaited; a rejection is logged `Failed to publish competition.member_added event` and the member stays added.

**`competition.prop_added`**
- Trigger: core `createProp` (`lib/core/props.ts:771-789`), shared by the web action and MCP `create_prop`, after commit. Conditions: the prop has a competition, `notifyMembers` is true, and `newPropAudience(competition)` is `"members"` (private competition that schedules by prop, `lib/competition-status.ts:96-102`).
- Recipients (`lib/notifications/prop-added.ts:37-47`, run under `withRLS(authorId)`): `competition_members` joined to `users` for that competition, `users.deactivated_at IS NULL`, `users.id != author`, `notificationEnabled("competition.prop_added")`, ordered by `users.id`. Admins of the competition included. (No empty-address filter here.)
- One event per recipient, all sharing one `correlation_id` (random UUID minted per prop, `:83`).
- `data`: `{ competition_id, competition_name, prop_id, prop_text, forecasts_due_date }` where the date is ISO or `null` (`:123-129`; null passes through as JSON `null`, `prop-added.test.ts:141`).
- `notify_link`: `${APP_BASE_URL}/competitions/<competitionId>/props/<propId>`.
- `manage_link`: `${APP_BASE_URL}/account`.
- Never throws to the caller by design: audience-resolution failure is logged `Failed to resolve new-prop audience` and it returns; publishes run with all-settled semantics, each failure logged `Failed to publish competition.prop_added event`; a final info line `New prop announced` with `recipients` and `failed` counts (`:91-146`). The prop stands regardless.

**`admin.announcement`**
- Trigger: server action `sendAnnouncement` (`lib/db_actions/admin-announcement.ts:90-167`); events built by `publishAnnouncement` (`lib/notifications/announcement.ts:46-81`). Section 4.
- Recipients: `resolveAnnouncementAudience` (`lib/notifications/announcement.ts:22-33`): `users` with `deactivated_at IS NULL`, `email != ''`, `notificationEnabled("admin.announcement")`, ordered by id. The sender is included. Test mode: the sending admin alone, regardless of their own preference.
- `data`: `{ subject, body, button_label }` (`button_label` omitted when there is no button).
- `notify_link`: the button's absolute URL, omitted when there is no button.
- `manage_link`: `${APP_BASE_URL}/account`.
- `correlation_id`: one UUID per send, shared by every recipient's event (`admin-announcement.ts:111`).
- Unsubscribe links: yes, per recipient (also on the test copy).

**`admin.manual_email`**
- Trigger: server action `sendManualEmail` (`lib/db_actions/admin-email.ts:33-142`), publish at `:113-120`. Section 4.
- Recipient: the one target user `{ email, name }`.
- `data`: `{ subject, body }` (both trimmed).
- No `notify_link`, no `manage_link`, no unsubscribe URLs (it cannot be turned off).
- `correlation_id`: a UUID minted by the action and also logged (`:112,124-131`).
- Awaited: a publish failure makes the action return an error.

### 3.2 `notificationEnabled()` and preferences (`lib/notifications/preferences.ts`)

- `notificationEnabled(type, fallback = notificationDefault(type))` returns a SQL boolean expression for any query with `users` in scope (`:30-39`):

```sql
coalesce((
  select np.enabled
  from notification_preferences np
  where np.user_id = users.id and np.notification_type = <type>
), <fallback>)
```

  Correlated, not joined, so users with no row still appear and take the default. Accepts only optional types (type-level). Also used by the admin Stats page to count opt-outs per type (`lib/admin-stats.ts:224-232`).
- **"A row exists only where they chose"**: table `notification_preferences(user_id int not null references users(id) on delete cascade, notification_type text not null, enabled boolean not null, updated_at timestamptz default now(), created_at timestamptz default now(), primary key (user_id, notification_type))` (`migrations/1789775726531_notification-preferences.ts:27-45`). `notification_type` is free text, not an enum. Nothing ever pre-populates rows.
- RLS: `read_all_notification_preferences` `FOR SELECT USING (true)` (an author resolving an audience must see other members' opt-outs); `write_own_notification_preferences` `FOR ALL USING (user_id = current_user_id()) WITH CHECK (user_id = current_user_id())` (`:47-62`; container tests `preferences.container.test.ts:149-182`).
- `getEffectivePreferences(db, userId)`: for every optional type, the stored value or the registry default (`:45-64`).
- `setPreference(db, userId, type, enabled)`: upsert on `(user_id, notification_type)` setting `enabled` and `updated_at = now()`; written even when it equals the default (`:77-93`). Takes a user id, not a session, so the unsubscribe link can use it.
- `manageLink(type)`: `${process.env.APP_BASE_URL}/account` for an optional type, `undefined` otherwise (`:103-106`).
- Account page: server actions `getNotificationPreferences()` (signed-in; errors `You must be signed in to read your notification settings`, `Failed to read your notification settings`) and `setNotificationPreference({ type, enabled })` (errors `You must be signed in to change your notification settings`, `That notification cannot be turned off` for a non-optional/unknown type, `Failed to save your notification setting`) (`lib/db_actions/notification-preferences.ts`). The UI lists optional types with label/description and one switch each; a switch saves on press; untouched settings are never written (`app/account/notification-settings.tsx:92-138`). Lede: `Which emails Haruspex sends you. A message written to you by an admin is not on this list: those are always delivered.`

### 3.3 Pub/Sub message (`lib/pubsub/client.ts`)

- Client: `@google-cloud/pubsub` `^6.4.1`, `new PubSub({ projectId: GCP_PROJECT_ID })`, created lazily once per process (`:50-57`). Credentials are ambient (workload identity).
- Topic: env `PUBSUB_TOPIC` (`haruspex-events-prod` / `haruspex-events-staging`, `k8s/*/configmap-env.yaml:12`); project env `GCP_PROJECT_ID` (`ethans-services`, `k8s/haruspex-base/configmap.yaml:8`). Both required at publish time; missing -> throws `Missing required environment variable: <NAME>` (`:5-9`; `client.test.ts:91-121`).
- `publishEvent(event)` (`:59-71`): `topic.publishMessage({ json: { ...event, correlation_id } })` where `correlation_id = event.correlation_id ?? randomUUID()`. Returns the Pub/Sub message id. Logs `Published event <event_type> (message <id>, correlation_id <id>)` to stdout.
- **Attributes: none. Ordering key: none.** The message data is the UTF-8 JSON of the object below; keys whose value is undefined are absent.

```jsonc
{
  "event_type": "competition.prop_added",        // picks the comms template
  "source": "haruspex",                           // comms picks the From address by this
  "timestamp": "2026-11-27T12:34:56.789Z",        // new Date().toISOString() at publish
  "correlation_id": "<uuid>",                     // always present after publishEvent
  "notify": [                                      // exactly one element from haruspex
    {
      "email": "reader@example.com",
      "name": "Reader Name",
      "unsubscribe_url": "<APP_BASE_URL>/unsubscribe?t=<urlencoded token>",          // optional types only
      "unsubscribe_post_url": "<APP_BASE_URL>/api/unsubscribe?t=<urlencoded token>"   // optional types only
    }
  ],
  "notify_link": "<absolute URL>",                // optional; the email's button
  "manage_link": "<APP_BASE_URL>/account",        // optional types only
  "data": { }                                     // per type, section 3.1
}
```

- Type definitions: `NotifyTarget`, `BaseEvent` (`:11-48`), mirrored by `comms/src/types.ts:1-35`.
- **One event per recipient**, always (`lib/notifications/prop-added.ts:65-71`, `lib/notifications/announcement.ts:39-43`): comms sends to `notify` targets in turn and nacks the whole message if one send throws (`comms/src/subscriber.ts:47-56`, `comms/src/handler.ts:138-154`), so a shared event would re-mail earlier targets on redelivery. The unsubscribe token is per reader, which also forces it.
- What comms does with each field (`comms/src/handler.ts`): unknown `event_type` -> warn and ack (dropped); empty `notify` -> warn and ack; From = resolver(`source`); subjects: member_added `You've been added to <competition_name|a competition>`; prop_added `New prop in <competition_name|your competition>`; manual and announcement `data.subject` trimmed or `A message from Haruspex`; `notify_link` is the action button URL (announcement label from `data.button_label`); `manage_link` and `unsubscribe_url` go in the footer; headers in section 5.

### 3.4 What happens when publishing fails

| Caller | Awaited? | Effect of a publish failure |
|---|---|---|
| member added (`competition-members.ts:618-642`) | no | logged; member stays added; action returns success |
| prop added (`core/props.ts:779`, `prop-added.ts`) | no (`void`) | logged per recipient; prop stands; other recipients still published |
| manual email (`admin-email.ts:113`) | yes | action returns `Failed to send email` (code `UNKNOWN_ERROR`) |
| announcement (`admin-announcement.ts:130-156`) | yes, all-settled | each failure logged `Failed to publish admin.announcement event`; if at least one recipient and none queued -> error `Failed to queue the announcement`; otherwise success `{ queued, failed }` and the UI says how many could not be queued |

"Success" everywhere means queued to Pub/Sub, not delivered; the UI says "queued".

### 3.5 Local/dev behaviour without Pub/Sub

There is no stub, no-op, or feature switch. With `GCP_PROJECT_ID` or `PUBSUB_TOPIC` unset, `publishEvent` rejects with `Missing required environment variable: ...`; with them set but no Google credentials the client library's publish rejects. The outcomes are exactly the table in 3.4: adding members and creating props work and log an error; the one-to-one email and (when all fail) the announcement report failure. See also section 8, Q6-Q8 for what an unset `JWT_SECRET`/`APP_BASE_URL` does to link building.

---

## 4. The two admin-written emails

### 4.1 Shared rules

- Who may send: a signed-in site admin (`is_admin`). The `/admin` layout shows non-admins `No access` / `Only admins can see this page.` (`app/admin/layout.tsx:9-18`), and each server action re-checks.
- Limits (`lib/manual-email.ts:9-10`, `lib/announcement.ts:12-13`): `SUBJECT_MAX_LENGTH = 200`, `BODY_MAX_LENGTH = 10_000`, `BUTTON_LABEL_MAX_LENGTH = 60`, `BUTTON_LINK_MAX_LENGTH = 2_000`. Lengths are measured after trimming, in UTF-16 code units (JavaScript string length).
- Body is markdown source, sent to comms as typed (trimmed). No greeting is merged in; the admin writes it. Hint under the box: `Markdown: **bold**, *italic*, ## Section, - list, [words](https://…). Line breaks are kept. No greeting is added; write your own.` (`components/email-body-field/email-body-field.tsx:70-71`).
- Logs never contain subject or body, only lengths, sender, target/recipient counts and the correlation id.

### 4.2 One-to-one (`admin.manual_email`)

- Page `/admin/users/<userId>/email` (`app/admin/users/[userId]/email/page.tsx`): non-numeric id or unknown user -> redirect `/admin/users`; user with empty email -> redirect `/admin/users/<id>`.
- Form (`send-email-form.tsx`): title `Email <name>`, kicker `New message`, lede `Goes to <email>. They will not be able to tell it was written by hand rather than sent by the app.`; fields Subject (placeholder `About your account`) and Message (placeholder `Write your message…`); button `Queue email` / `Queueing…`. Client validation messages: `A subject is required`, `Keep the subject under 200 characters`, `A message is required`, `Keep the message under 10000 characters`. On success: toast `Email queued` / `Queued for <email>.`, then navigate to `/admin/users`.
- Server action `sendManualEmail({ userId, subject, body })` (`lib/db_actions/admin-email.ts:33-142`), in order: not signed in -> `You must be logged in to send email`; not admin -> `Only admins can send email`; trim both; either empty -> `Subject and body are both required`; too long -> `Subject must be 200 characters or fewer` / `Body must be 10000 characters or fewer`; recipient = `v_users` row by id (no active check: a deactivated user can be emailed) else `User not found`; blank email -> `That user has no email address on file`; publish (awaited); return `{ email }`. Any throw -> `Failed to send email`.

### 4.3 Announcement (`admin.announcement`)

- Page `/admin/announcements` (`app/admin/announcements/page.tsx`, `announcement-form.tsx`): title `Send an announcement`, kicker `Announcement`, lede `Goes to every active user who has not turned announcements off. Each email carries a link to unsubscribe.` Fields: Subject (placeholder `Ideas for next season`), Message (placeholder `Hello fellow forecasters,`), Button label (optional; hint `Fill in both the label and the link, or leave both empty.`; placeholder `Suggest a prop`), Button link (optional; hint `A path on Haruspex, like /props/suggest, or a full https:// URL.`; placeholder `/props/suggest`).
- Client validation messages: as 4.2 plus `Keep the label under 60 characters`, `That link is too long`, `A button needs a link too`, `A button needs a label too`, `Use a path like /props/suggest, or an https:// URL`.
- Two actions on the form:
  - `Send a test to me` -> `sendAnnouncement({ ...values, test: true })`; toast `Test queued` / `A copy is on its way to you.`; stays on the page.
  - `Send to everyone` -> first `getAnnouncementAudienceSize()` (fresh count), then a confirm dialog titled `Send to <n people|1 person>?` with `“<subject>” will be queued for <n people> at once. This cannot be undone.`, or when the count is 0 `Nobody would receive this: every active user has turned announcements off.` with Send disabled. Confirm -> `sendAnnouncement({ ...values, test: false })`; toast `Announcement queued` with `Queued for <n> person|people.` or `Queued for <n> person|people; <f> could not be queued.` (destructive style); then navigate to `/admin`.
- `validateAnnouncement(input, baseUrl)` (`lib/announcement.ts:60-113`), server side with `baseUrl = APP_BASE_URL ?? ""`: trim all four; subject or body empty -> `Subject and body are both required`; over limits -> `Subject must be 200 characters or fewer` / `Body must be 10000 characters or fewer`; label and link both empty -> no button; only one -> `A button needs both a label and a link, or neither`; `Button label must be 60 characters or fewer`; `Button link must be 2000 characters or fewer`; unresolvable link -> `Button link must be a path like /props/suggest or an https:// URL`.
- `resolveButtonLink(link, baseUrl)` (`:38-52`): a link starting with `/` but not `//` -> `baseUrl` with trailing slashes stripped + link; otherwise it must parse as a URL with protocol `https:` and is returned as the URL's normalised string; anything else (http, `//host`, bare words) -> null.
- `sendAnnouncement` (`lib/db_actions/admin-announcement.ts:90-167`): gate errors `You must be logged in to send announcements` / `Only admins can send announcements`; validation error as above; test with a blank admin email -> `You have no email address on file to send a test to`; test recipients = `[{ id, email, name }]` of the admin; otherwise the audience query under `withRLS(admin.id)`; publish; errors `Failed to queue the announcement` (recipients > 0 and none queued) or `Failed to send the announcement` (thrown); success `{ queued, failed }`. An empty audience returns success `{ queued: 0, failed: 0 }`.
- `getAnnouncementAudienceSize()`: admin-gated count of the same audience; error `Failed to count recipients`.

### 4.4 Markdown dialect (`lib/email-markdown.ts`) and what comms renders

Haruspex preview:

- Parser: `marked` `^18.2.1` (installed 18.2.1), `package.json:48`.
- Options: `EMAIL_MARKDOWN_OPTIONS = { gfm: true, breaks: true }` (`:21`), called as `marked.parse(source, { gfm: true, breaks: true, renderer, async: false })` (`:59-65`).
- Custom renderer on top of marked's default (`:44-53`):
  - `html` tokens (block or inline raw HTML): output the token text HTML-escaped (`& < > " '` -> `&amp; &lt; &gt; &quot; &#39;`), i.e. printed as typed, never rendered.
  - `link`: render the inline children; if `isSafeHref(href)` is false output just the text; else `<a href="<escaped href>" class="riso-md-link" target="_blank" rel="noopener noreferrer">text</a>`.
  - `image`: output the escaped alt text only.
  - `isSafeHref(href)` (`:24-33`): `new URL(href)` must parse and have protocol `https:`, `http:` or `mailto:`. Relative links (`/props/suggest`) are therefore not links (`email-markdown.test.ts:50-57`).
- Sanitisation model: no separate sanitiser; safety rests on marked escaping text and these three overrides. Everything else marked's GFM default renderer emits passes through (headings h1-h6, paragraphs, `<br>` for single newlines, strong/em/del, lists, blockquote, code, hr, tables, autolinked bare URLs).
- Tests (`lib/email-markdown.test.ts`): `## New Site Name` -> `<h2>New Site Name</h2>`; `Thanks,\nEthan` -> `Thanks,<br>Ethan`; `<script>` and `<b>` appear escaped; `[click](javascript:alert(1))` -> `click` with no `javascript:`; a quote in an href cannot break out of the attribute.

Preview behaviour (`components/email-body-field/email-body-field.tsx:80-148`): a two-button segmented control `Write` / `Preview`; the textarea (14 rows) stays mounted and is only hidden while previewing; an empty/whitespace body previews as `Nothing to preview yet.`; otherwise the rendered HTML is injected. A character counter shows `<length>/<limit>` of the untrimmed value. Preview styling: h1 and h2 the same size (1.3125rem), h3-h6 the same smaller size (1.0625rem), links in ink colour.

comms rendering (`comms/src/emails/markdown-body.tsx`), which the preview claims to match:

- `marked` `^15.0.12` (installed 15.0.12, `comms/package.json:17`), `marked.lexer(source, { gfm: true, breaks: true })` (`:26-31`), then tokens are turned into React Email elements by hand: paragraph; heading (depth 1-2 -> `h2`, deeper -> `h3`); list (ordered keeps `start`); blockquote; hr; fenced/indented code as monospace pre-wrap text; inline strong, em, del, codespan, br, link (same `isSafeHref` rule, else its words), image -> alt text, escape; **any other block token (html, table, ...) is printed as its raw source text, any other inline token as its raw text** (`:104-111,181-184`).
- Subject fallback `A message from Haruspex` when the trimmed subject is empty (`comms/src/handler.ts:52-76`).

---

## 5. Unsubscribe

### 5.1 Token (`lib/notifications/unsubscribe-token.ts`)

- Format: `<userId>:<type>:<signature>` (`:39-45`).
  - `userId`: the user's integer id in decimal.
  - `type`: an optional notification type string (`competition.member_added`, `competition.prop_added`, `admin.announcement`).
  - `signature`: lowercase hex of HMAC-SHA256 over the UTF-8 string `<userId>:<type>`, keyed with the UTF-8 string value of env `JWT_SECRET` (`:27-37`). 64 hex characters.
- No expiry, no nonce, no stored state. Rotating `JWT_SECRET` invalidates every link at once and is the only revocation (`:17-19`; test `:24-31`). `JWT_SECRET` unset/empty -> signing and verifying throw `JWT_SECRET is not set` (`:27-33`; test `:72-78`).
- Verification `verifyUnsubscribeToken(token)` -> `{ userId, type }` or null (`:48-80`): split on `:` must give exactly 3 parts; `parseInt(part0, 10)` must not be NaN; `type` must be an optional notification (checked **before** the signature; a correctly signed token for `admin.manual_email` is refused, test `:50-56`); recompute the HMAC over `<parsed userId>:<type>`; hex-decode both; lengths must match; constant-time compare.
- Links `unsubscribeLinks(userId, type)` (`:90-100`): `token = encodeURIComponent(signed)` (so `:` becomes `%3A`);
  - `page`: `${APP_BASE_URL}/unsubscribe?t=<token>` (asks);
  - `post`: `${APP_BASE_URL}/api/unsubscribe?t=<token>` (acts).
- Scope of power: turn one notification off or back on for one reader. Nothing else.

Test vectors. The repo's tests only round-trip (`unsubscribe-token.test.ts:15-22`: with `JWT_SECRET=test-secret`, `signUnsubscribeToken(7, "competition.prop_added")` verifies to `{ userId: 7, type: "competition.prop_added" }`) and reject `""`, `not-a-token`, `7:competition.prop_added`, `7:competition.prop_added:`, `7:competition.prop_added:zz`, `:::`, `seven:competition.prop_added:abcd` (`:58-70`), plus `7:competition.prop_added:deadbeef` (`app/api/unsubscribe/route.test.ts:97-102`). No literal signed token is in the repo; these were computed for this document with the algorithm above (Node `crypto.createHmac("sha256", secret).update(data).digest("hex")`):

| `JWT_SECRET` | token | decodes to |
|---|---|---|
| `test-secret` | `7:competition.prop_added:1ea0da0174fa49354dfb0678079b9de6b5b0a1bfdad1292637bb53b5a2b6fe82` | user 7, `competition.prop_added` |
| `test-secret` | `7:admin.announcement:3f9adc92829dbe2e89a9c8beae43df609586f665525f99b5e42af797023722d7` | user 7, `admin.announcement` |
| `e2e` | `1:competition.member_added:a5aeac5381186fd9290a98a449ec6085e4c78154bc72154a042a21db6e92ab26` | user 1, `competition.member_added` |

As a link (first row, base `https://haruspex.fyi`): `https://haruspex.fyi/unsubscribe?t=7%3Acompetition.prop_added%3A1ea0da01...fe82`.

### 5.2 `GET /unsubscribe` — only asks (`app/unsubscribe/page.tsx`, `unsubscribe-sheet.tsx`)

- Public (no session read); query `t` (token) and `done`.
- Never writes. `done` is cosmetic: it only chooses which message to show.
- States:
  - token missing/invalid (or type not optional) -> kicker `Unsubscribe`, title `This link is not valid`, text `It may have been mangled in transit, or it may be older than the key that signed it. Your settings are unchanged.` and `Every notification can be set from your account page.` (link `/account`).
  - valid, no `done` ("ask") -> kicker `Unsubscribe`, title `Stop sending <label, first letter lower-cased>?`, the type's description, one button `Turn it off` (a plain HTML form: `method="post" action="/api/unsubscribe?t=<urlencoded token>"`, hidden field `enabled=false`), then `Nothing is switched off until you press it. To set each notification separately, use your account page.`
  - `done=off` -> kicker `Unsubscribed`, title `No more <label lower>`, `That is switched off. Nothing else about your account has changed.`, button `Actually, keep sending these` (same form with `enabled=true`), `Everything else is on your account page.`
  - `done=on` -> kicker `Back on`, title `You will get <label lower> again`, `Switched back on.`, `Everything else is on your account page.`
- Works with no JavaScript (real form POST). Back link `Haruspex` -> `/`.

### 5.3 `POST /api/unsubscribe` — acts (`app/api/unsubscribe/route.ts`)

- Public; POST only; no cookie, no CSRF token (the signed token is the credential) (`:6-22`).
- Token: query parameter `t` only (`:24-25`).
- Invalid/missing token -> **400**, `content-type: text/plain; charset=utf-8`, body `This unsubscribe link is not valid.`; logs only the token length (`:27-37`).
- Desired state `enabled` (`:85-97`): if query has `enabled`, it is `enabled === "true"`; else parse the body as form data and use `form.enabled === "true"`; no body / not a form -> `false`. So RFC 8058's body `List-Unsubscribe=One-Click` means off.
- Write: `withRLS(userId, trx => setPreference(trx, userId, type, enabled))` — as that reader, so the row passes its own write policy (`:42-43`; `route.test.ts:60-72`). Upsert; pressing twice is harmless; turning back on updates the same row (`route.container.test.ts:71,110`).
- Write failure -> **500**, text/plain `Something went wrong. Please try again.` (a mail client retries a 500) (`:44-54`).
- Success response (`:62-75`):
  - request `Accept` header contains `text/html` (the page's form) -> **303** to `${APP_BASE_URL ?? request origin}/unsubscribe?t=<urlencoded token>&done=<on|off>`;
  - otherwise (mail client one-click) -> **200**, text/plain, body `Unsubscribed. You will not get these again.` or `Turned back on.`
- No check that the user still exists or is active.

### 5.4 What comms adds to the mail (`comms/src/handler.ts:28-36`, `comms/src/mailer.ts:30-36`)

- When the target has `unsubscribe_post_url`: headers `List-Unsubscribe: <<unsubscribe_post_url>>` (the URL in angle brackets) and `List-Unsubscribe-Post: List-Unsubscribe=One-Click`. Both or neither.
- The footer prints `unsubscribe_url` (the asking page) and, when present, `manage_link` as "Manage notifications". The acting URL is never printed.

---

## 6. Feature flags

### 6.1 Storage

- Table `feature_flags` (`migrations/1732111393592_create-table-feature-flags.ts:5-16`, plus timestamps from `1743559965925`): `id serial primary key`, `name text not null`, `user_id integer null references users(id)`, `enabled boolean not null default false`, `updated_at`, `created_at`. Unique `(name, user_id)` **NULLS NOT DISTINCT** (constraint `feature_name_user_id_unique`), so at most one default row and one row per user per name.
- `user_id IS NULL` = the default for everyone; a non-null `user_id` = that user's override.
- View `v_feature_flags` = flags left-joined to users: `id, name, user_id, enabled, user_name, user_email, user_is_admin` (`migrations/1768376738912_complete-idp-migration.ts:68-85`; type `types/db_types.ts:377-386`).
- No row-level security was found on `feature_flags` in the migrations that mention it; reads and writes go through the plain connection.
- Seed history: `2025-forecasts` (default, off) was inserted then deleted by migrations; `personal-props` was inserted for `user_id = 1`, enabled (`migrations/1742986038982_add-flag-personal-props.ts`).

### 6.2 Evaluation (`lib/core/feature-flags.ts:11-38`)

```sql
select enabled from feature_flags
where name = $name and (user_id = $userId or user_id is null)
order by user_id nulls last
limit 1
```

- The user's own row wins over the default row; neither -> **false**. A user row with `enabled = false` turns a default-on flag off for that user.
- Throws on a database error (callers convert). Logs every check at info.
- There is no anonymous evaluation: a user id is required.

### 6.3 Flag names in use

Only **`personal-props`**. Where it is checked:

- `lib/core/props.ts:652-666` — creating a personal prop (web action and MCP `create_prop`): off -> `You cannot create personal propositions`.
- `app/props/page.tsx:27-41` and `app/props/new/page.tsx:19-33` — the personal props list and new-prop pages: off -> `Not available` / `Personal props are not turned on for your account.`; a failed check renders the error page with the error text.
- `components/navbar/navbar.tsx:49,113-121` — the `Your props` (`/props`) nav link exists only when the flag is on (via the API below).
- Not checked when listing, reading or resolving existing personal props (including MCP `list_props personal: true`, `get_prop`, `resolve_prop`).

### 6.4 API endpoint (`app/api/feature-flags/[featureName]/route.ts`)

`GET /api/feature-flags/<featureName>`; `force-dynamic`, `nodejs`. The response is always **HTTP 200 with a bare JSON boolean body** (`true` or `false`):

- no signed-in user -> `false`;
- `hasFeatureEnabled({ featureName, userId: user.id })` success -> its boolean;
- a failed result or a thrown error -> `false` (logged with `console.error`).

The path is not in `PUBLIC_ROUTES`, so a request with no session never reaches the handler (the proxy redirects it to `/login`). Client hook `useFeatureFlag(name)` (`hooks/useFeatureFlag.ts`): fetches with `cache: "no-store"`, treats non-OK as `false`, and reports `enabled: data ?? false`.

`hasFeatureEnabled({ featureName, userId })` (`lib/db_actions/feature_flags.ts:16-51`): the signed-in user must be `userId`, else error `Unauthorized`; database failure -> `Failed to check feature flag`.

### 6.5 Admin operations

Server actions, each requiring a site admin (`lib/db_actions/feature_flags.ts`):

- `getFeatureFlags()` -> every `v_feature_flags` row. Errors `Only admins can get all feature flags`, `Failed to retrieve feature flags`.
- `createFeatureFlag({ featureFlag: { name, user_id, enabled } })` -> new id. Any name is accepted. Errors `Only admins can create feature flags`, `Failed to create feature flag` (including a unique violation).
- `updateFeatureFlag({ id, enabled })` -> sets `enabled` by id (succeeds even if no row matched). Errors `Only admins can update feature flags`, `Failed to update feature flag`.
- Both writes revalidate `/admin/feature-flags`. There is **no delete** and no rename.

Page `/admin/feature-flags` (`app/admin/feature-flags/*`): lists feature names found in the table, sorted; per feature a three-state default toggle (on / off / `Not set` when no default row exists — setting it creates the default row, toast `Default flag created`; otherwise updates it, toast `Feature flag updated`; description `The default for "<name>" is now on|off.`), and an expandable per-user list (`No users` or `<n> user(s)`), sorted by user name, each with a toggle (toast `<who> is now on|off.`), plus `+ Add forecaster`: pick a user not already overridden from all users, then press on/off to create the row (toast `User-level flag created` / `<name> is now on|off for "<feature>".`). The UI cannot introduce a new feature name; a name appears only once some row for it exists. Empty table: `No feature flags are defined.`

---

## 7. Bug reports / feedback (`components/bug-report/*`)

- Entry point: a bug icon button in the navbar, rendered only for a signed-in user (`components/navbar/navbar.tsx:269`), title/label `Report a problem`.
- Dialog (`bug-report-dialog.tsx`): title `Report a problem`; description `Something broken, wrong or confusing? Say what you were doing and what happened. The page you’re on and your account are attached.`; one textarea labelled `What went wrong?` (7 rows, placeholder `I opened a prop and the chart was empty…`) with a counter against `BUG_REPORT_MAX_LENGTH = 5_000`; buttons `Cancel` and `Send` (`Sending…`). Submit is disabled while sending, when the trimmed text is empty, or when it exceeds 5,000 characters. The trimmed text is what is sent.
  - Success: description becomes `Thanks — your report is in.` with a `Close` button; the text is cleared when the dialog closes.
  - Failure: field error `That didn’t send. Your text is still here; try again in a moment.`; the text is kept. The dialog cannot be closed while sending.
- Destination: **Sentry user feedback**, not haruspex. Nothing is stored in the database and there is no admin page (`bug-report-button.tsx:11-24`). Call (`:32-44`):

```ts
Sentry.sendFeedback(
  {
    message,                         // the trimmed text
    name: user.name,
    email: user.email,
    url: window.location.href,
    source: "navbar-bug-button",
    tags: { user_id: user.id },
  },
  { includeReplay: true },
);
```

- `sendFeedback` (not `captureFeedback`) is used because it waits for Sentry to accept and rejects otherwise, including when the browser client is not running, so the dialog can report failure honestly.
- Transport: the browser Sentry SDK (`@sentry/nextjs` `^11.16.0`), DSN from `NEXT_PUBLIC_SENTRY_DSN` (inlined at build; unset in local dev, which leaves the browser client off and makes every report fail), sent through the tunnel route `/monitoring` (`next.config.mjs:62`), which is a public route so signed-out or cookieless telemetry is not redirected to the login page (`proxy.ts:23-28`). Session replay integration is on (`instrumentation-client.ts:21`); the buffered replay is flushed with the report. Notification of new reports is by Sentry alert rules.

---

## 8. Surprises, quirks and apparent bugs

- **Q1. `list_props` never returns options.** `listProps` selects `v_props` only and never attaches options (`lib/core/props.ts:115-166`), and `propResult` maps a missing list to `[]` (`lib/mcp/tools.ts:128`), so choice props list with `options: []`; only `get_prop`/`create_prop`/`resolve_prop` carry them. The design doc says list rows include options (`docs/superpowers/specs/2026-11-19-mcp-server-design.md:170`). Reads as an omission; no test asserts either way.
- **Q2. `create_prop` promises a rule nothing enforces.** The description says a private-competition prop "needs both" deadlines, but the core validates deadlines only when both are supplied (`lib/core/props.ts:600-620`) and no database constraint requiring them was found. A private-competition prop with one or no deadline is accepted. The spec records this as deliberate ("validated together as the core does today", spec `:96-101`).
- **Q3. Schema vs core on text length.** Input schema is `text: z.string().min(1)` (`lib/mcp/server.ts:247`) while the core requires 8 trimmed characters; a 1-7 character text passes the schema and fails as a tool error `text: Proposition text must be at least 8 characters long`.
- **Q4. Gate order.** Scope is checked before the user lookup (`lib/mcp/auth.ts:223-245`), and the insufficient-scope challenge advertises only `haruspex:read` while its description names both.
- **Q5. `ERR_JOSE_GENERIC` is treated as an outage.** Any bare jose error becomes 503 rather than 401 (`lib/mcp/auth.ts:62-66`); the comment explains this is how jose reports a non-2xx JWKS response.
- **Q6. An unset `JWT_SECRET` breaks "fire-and-forget".** `unsubscribeLinks` throws synchronously. In `addCompetitionMemberById` it is called after the commit but inside the outer `try` (`lib/db_actions/competition-members.ts:613-617`), so the action would return `Failed to add member` although the member was added. In `announcePropAdded` and `publishAnnouncement` it is called inside the `map` callback before all-settled can catch it (`lib/notifications/prop-added.ts:107-108`, `lib/notifications/announcement.ts:52-53`), so `announcePropAdded` would reject despite "never throws" (an unhandled rejection, since the caller uses `void`). Only reachable with a misconfigured secret.
- **Q7. An unset `APP_BASE_URL` yields literal `undefined/...` links** in `notify_link`, `manage_link` and both unsubscribe URLs (`lib/notifications/unsubscribe-token.ts:95`, `lib/notifications/preferences.ts:105`, `lib/notifications/prop-added.ts:121`, `lib/db_actions/competition-members.ts:630`). No guard.
- **Q8. `??` vs `||` on `APP_BASE_URL`.** The MCP gate uses `||` (`lib/mcp/auth.ts:235`); the unsubscribe redirect and the announcement use `??` (`app/api/unsubscribe/route.ts:63`, `lib/db_actions/admin-announcement.ts:102`). An empty-string value therefore behaves differently in each place.
- **Q9. Token parsing is lenient.** `parseInt` accepts leading zeros, whitespace and trailing junk (`07`, `7abc`), and the signature is recomputed over the parsed number, so non-canonical user-id spellings verify; hex decoding is case-insensitive and stops at the first invalid character, so a valid signature with trailing non-hex characters also verifies (`lib/notifications/unsubscribe-token.ts:57-76`). No privilege is gained (the HMAC still covers the canonical `<id>:<type>`), but a strict reimplementation would reject inputs the original accepts.
- **Q10. `done` is unauthenticated cosmetics.** `/unsubscribe?t=<valid>&done=off` shows "No more ..." without anything having been written (`app/unsubscribe/page.tsx:13-14,35`).
- **Q11. Query `enabled` wins over the body** in `POST /api/unsubscribe` (`route.ts:85-89`): `?t=...&enabled=true` with a one-click body turns the notification on.
- **Q12. Markdown parity is weaker than claimed.** Haruspex previews with `marked` 18.2.1 through marked's HTML renderer; comms renders with `marked` 15.0.12 by walking lexer tokens (`comms/package.json:17`, `comms/src/emails/markdown-body.tsx`). Known divergences: GFM tables render as a table in the preview but as raw source text in the email; raw HTML and other unknown blocks are printed escaped in both; headings h1-h6 are distinct elements in the preview (styled to two sizes) but collapse to h2/h3 in the email; the preview adds `class`/`target`/`rel` to links. Any lexer difference between the two major versions is also live.
- **Q13. Prop-added audience has no empty-address filter**, unlike the announcement audience (`lib/notifications/prop-added.ts:37-47` vs `lib/notifications/announcement.ts:29`); a member with an empty email would be published to.
- **Q14. Manual email may target a deactivated user** (`lib/db_actions/admin-email.ts:91-99` reads `v_users` by id with no active check), while announcements and prop/member notifications exclude deactivated users.
- **Q15. `competition.member_added` has no caller-supplied correlation id** and its `data` carries no role (`lib/db_actions/competition-members.ts:618-636`).
- **Q16. Test fixtures still use `source: "forecasting"`** (`lib/pubsub/client.test.ts:29`); production code sends `"haruspex"`. comms picks the From address by `source`, so the value matters.
- **Q17. `updateFeatureFlag` reports success for a non-existent id** (`lib/db_actions/feature_flags.ts:180-196`); there is no way to delete a flag row or to add a new flag name from the UI.
- **Q18. The feature-flag API can never return an error status**; failures are indistinguishable from "off" (`app/api/feature-flags/[featureName]/route.ts:15-36`).
- **Q19. The flag gates creation only.** With `personal-props` off, existing personal props remain listable, readable and resolvable through MCP (section 6.3).
- **Q20. Resolve notes on overwrite.** Overwriting without changing void-ness and without `notes` keeps the previous notes; switching between void and answer without `notes` clears them (`lib/core/props.ts:469-476`).
- **Q21. `list_categories` has no ordering** (`lib/core/categories.ts:24`), and `list_competitions` is ordered by name descending (`lib/core/competitions.ts:42`).
- **Q22. Spec vs code drift.** The spec lists six tools and three prop statuses; the code has a seventh admin-only tool and a fourth status `voided`, plus `voided` on `resolve_prop` (`docs/superpowers/specs/2026-11-19-mcp-server-design.md:21-22,170-173`). The spec says the write-scope step-up is decided by reading the JSON-RPC body in the gate; the code delegates it to the SDK's per-tool `scopeChallenge` (`lib/mcp/server.ts:32-39`).
- **Q23. `route.test.ts` and `server.test.ts` mock the tools module without `listSuggestedPropsTool`** and use a non-admin caller, so the admin tool's registration is covered only by the container test (`tests/integration/mcp-server.integration.test.ts:202-278`).
- **Q24. Publish logging uses `console.log`**, not the structured logger (`lib/pubsub/client.ts:67-69`); the feature-flag route uses `console.error`.
