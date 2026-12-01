# MCP task: running note

## State (2026-11-28)

DONE. `gofmt -l internal/mcp` prints nothing. From `api/`:
`go vet ./internal/mcp/... ./cmd/...`, `go test -count=1 ./internal/mcp/...`
(also `-race`), `go build ./...` and `go test -count=1 ./cmd/...` pass. The
database tests RAN (Docker up): 29 top-level tests, 148 subtests, none skipped.

Security fixes after review (2026-11-28): every tool checks its own scope
where it runs; validation output, array arguments and batches are bounded.
See "Security fixes after review" below. Same gates, all passing.

`list_suggested_props` is wired: `mcp.SuggestionsFrom(d.Ops)` over
`ops.Service.ListSuggestedProps`, tested against the real operation for an
admin and a non-admin.

## Files (`api/internal/mcp/`)

| File | What |
|---|---|
| `doc.go` | Package doc: the shape of a request |
| `handler.go` | `Options`, `Register`, `New`, `Handler`: methods, the gate's refusals, GET/DELETE 405, one SDK handler per protocol era, `X-Accel-Buffering`; the batch bound (`batchTooLong`) |
| `metadata.go` | `Metadata`, `MetadataPath`: the RFC 9728 document |
| `server.go` | Per-request `mcpsdk.Server`; tools/list order and "Tool X not found"; every tool's own scope check (the authority); the per-tool 403 challenge and its strict parser (`confidentToolCalls`); the per-request call budget; validation entry point |
| `schemas.go` | The seven declarations (names, titles, descriptions, schemas, annotations, scopes), verbatim |
| `zod.go` | One schema description gives both the JSON Schema the old SDK listed and Zod's validation issues; the issue, text and array-item caps |
| `tools.go`, `names.go` | Tool bodies over `ops`; name resolution |
| `results.go` | Output shapes, status collapse, ISO dates, JSON.stringify-compatible text |
| `suggestions.go` | `SuggestionLister`, `SuggestionsFrom` (the adapter over ops), `Suggestion`, `SuggestionRow`, `NewSuggestion`, `list_suggested_props` |
| `testdata/tools.golden.json` | The old tools/list for a site admin, captured from the old SDK running the old Zod definitions, reviewed against them |
| `testdata/zod_vectors.jsonl` | 132 argument vectors with the old SDK's validation text for each |
| `testdata/oldsdk/` | The two Node scripts that produced them. They use only the repository's installed `node_modules`: no network, no database |

Outside the directory:
- `cmd/haruspex/routes.go`: the import and the line
  `mcp.Register(mux, mcp.Options{Config: d.Config, Ops: d.Ops, Auth: d.Auth, Suggestions: mcp.SuggestionsFrom(d.Ops)})`.
  No `Deps` change.
- `cmd/haruspex/server_test.go`: one token. `TestServer` used `/mcp` as its
  example of an unknown API path, which stopped being true once `/mcp` was
  served (it now answers the gate's 503, since the test config has no
  `MCP_RESOURCE_URL`). It now uses `/mcp/x`, which is still unknown.

## Exported API

```go
const Path = "/mcp"
const MetadataPath = "/.well-known/oauth-protected-resource/mcp"
type Operations interface { // *ops.Service satisfies it
    ListCompetitions(ctx, *ops.Caller) ([]ops.CompetitionWithRole, error)
    ListCategories(ctx, *ops.Caller) ([]ops.Category, error)
    ListProps(ctx, *ops.Caller, competitionIDs, userIDs []ops.NullableID) ([]ops.VProp, error)
    GetProp(ctx, *ops.Caller, propID int64) (*ops.PropWithOptions, error)
    ListForecasts(ctx, *ops.Caller, ops.ForecastFilter) ([]ops.VForecast, error) // get_prop's your_forecast
    CreateProp(ctx, *ops.Caller, ops.PropCreate) (*ops.PropCreated, error)
    ResolveProp(ctx, *ops.Caller, propID int64, ops.ResolveRequest) error
}
type Options struct { Config config.Config; Ops Operations; Auth *auth.Service;
    Suggestions SuggestionLister; Now func() time.Time; Log *slog.Logger }
func Register(mux *http.ServeMux, o Options)   // both paths, every method
func New(o Options) *Handler                     // /mcp only
func (h *Handler) ServeHTTP(w, r)
func Metadata(cfg config.Config) http.Handler   // the metadata document only
type SuggestionLister func(ctx context.Context, caller *ops.Caller) ([]Suggestion, error)
type SuggestedPropsSource interface { ListSuggestedProps(ctx, *ops.Caller) ([]ops.VSuggestedProp, error) }
func SuggestionsFrom(src SuggestedPropsSource) SuggestionLister // the server's lister
type Suggestion struct { ID; Text; Notes *string; SuggestedBy SuggestedBy; SuggestedAt string;
    Status string; DecidedAt *string; DecidedBy *string }   // the tool's JSON names
type SuggestedBy struct { ID int64; Name, Email string }
type SuggestionRow struct { ID; PropText; Notes *string; CreatedAt time.Time; UserID; UserName;
    UserEmail; Status *string; DecidedAt *time.Time; DecidedByName *string }
func NewSuggestion(r SuggestionRow) Suggestion   // the old mapping: null status = "undecided", ISO dates
```

## `list_suggested_props`

`Options.Suggestions` is a `SuggestionLister` (a function, so tests can pass
a fake). The server passes `SuggestionsFrom(d.Ops)`: it calls
`ops.Service.ListSuggestedProps`, which makes the site-admin check itself,
and maps each `ops.VSuggestedProp` through `NewSuggestion` (null status is
"undecided", dates toISOString, `decided_by` is the decider's name). The
operation's refusal ("Only admins can view suggested props") and failure
("Failed to retrieve suggested props") pass through as the tool's text.
Besides that check, the tool is registered only for site admins, so other
callers get "Tool list_suggested_props not found". With `Suggestions` nil
(tests only) nobody is offered the tool.

Tests against the real operation (`tools_test.go`,
`TestListSuggestedPropsEndToEnd`, over HTTP with the same wiring as
`routes.go`): the admin's default queue, `status: "all"` with who decided,
order and limit with the total, every column of a real row, the tool unknown
to a non-admin, and the operation's non-admin refusal shown as the tool error.

## How the old behaviour is kept

- **Gate:** `auth.AuthenticateBearer`; a `*auth.BearerError` is answered with
  `WriteHeaders`, its status, and `{"error","error_description"}` (no
  `"error"` when there was no token). Bodies are written in the old member
  order, `Content-Type: application/json`, no HTML escaping.
- **Methods:** `POST`, `GET`, `DELETE` and `HEAD` (as GET) pass the gate;
  `OPTIONS` is 204 with `Allow: DELETE, GET, HEAD, OPTIONS, POST` and no gate
  (Next's automatic OPTIONS); anything else is a bare 405 with no `Allow`
  (Next's answer for an unexported method). With a valid token, GET and
  DELETE get the old SDK's 405, `Allow: POST`,
  `{"jsonrpc":"2.0","error":{"code":-32000,"message":"Method not allowed."},"id":null}`.
- **Per-tool scope challenge:** the body is read (bounded at 4 MiB) and
  every JSON-RPC request in it inspected before the SDK sees it; a
  `tools/call` naming a tool this caller is offered, whose scope the token
  lacks, is `auth.RequireScope`'s 403. Unknown tools and `tools/list` are
  never challenged. This comes before argument validation, as it did. It
  answers only for calls it can read with certainty; it is not the
  authority (every tool checks its own scope, below).
- **Transport:** stateless (no `Mcp-Session-Id`, bare `tools/call` needs no
  initialize). The old SDK framed a 2025-era reply as an event stream and a
  2026-07-28 reply as plain JSON; the Go SDK frames both one way, so there
  are two SDK handlers chosen by `MCP-Protocol-Version` (the same test the
  SDK uses). SSE replies get `X-Accel-Buffering: no` as the old ones had.
  The SDK's DNS-rebinding check is off (the old route had none, and the gate
  runs first). Body bound 4 MiB, 413 above it, as before. Batches (served
  by the SDK to 2025-03-26 and earlier only) are bounded at 50 messages.
- **Server:** `haruspex` / `1.0.0`, no instructions, capabilities exactly
  `{"tools":{"listChanged":true}}` (an empty non-nil `Capabilities` stops
  the Go SDK's default `logging`). Built per request, so the admin tool is
  registered only for a site admin. A middleware restores registration order
  in `tools/list` (the Go SDK sorts by name) and the old
  `-32602 "Tool <name> not found"` (the Go SDK says `unknown tool "<name>"`).
  `SetCacheable` makes every list result `cacheScope: "private"`,
  `ttlMs: 0`, as the old 2026-07-28 replies were; the Go SDK's default is
  "public", which would have let a shared cache hand an admin's tool list to
  others.
- **Schemas:** passed to the SDK as ordered JSON built from `zod.go`, so the
  listed input and output schemas are byte-identical to the old ones
  (`TestToolDeclarationsMatchTheOldServer`, and `TestWireFormat` finds each
  one verbatim on the wire and compares every tool member by member).
- **Validation:** low-level `Server.AddTool`, so the Go SDK does not
  validate; `zod.go` reproduces Zod 4: issue order (shape order, element
  order), "aborted" union semantics, safe-integer bounds, the datetime
  regular expression, `received undefined/null/array/Infinity`, the `", "`
  join and the `Input validation error: Invalid arguments for tool <name>: `
  prefix. All 132 captured vectors match (`TestArgumentValidationMatchesZod`),
  unchanged, with the caps below in force.
- **Results:** structured content plus two text blocks, the summary and
  `JSON.stringify` of the data (no HTML escaping, U+2028/U+2029 raw, members
  in the old order). Errors are `isError` with one text block.

## Differences a client can observe (for DECISIONS.md)

1. **Read tools' annotations carry `idempotentHint: false`.** The old ones
   were `{readOnlyHint: true, openWorldHint: false}`; the Go SDK always writes
   `idempotentHint` (its `MarshalJSON`). It is the default meaning of leaving
   it out. Write tools are identical.
2. **Envelope member order.** The SDK's own structs fix the order of a tool
   entry's members (`annotations, description, inputSchema, name,
   outputSchema, title`), of the initialize result and of the JSON-RPC
   envelope. JSON objects are unordered; the schemas inside are byte-exact.
3. **2025-era list results carry `ttlMs: 0, cacheScope: "private"`.** The
   old 2025 replies had neither member (its 2026-07-28 replies had exactly
   these). 2025 clients ignore unknown members.
4. **`server/discover` lists five `supportedVersions`** (`2026-07-28`,
   `2025-11-25`, `2025-06-18`, `2025-03-26`, `2024-11-05`); the old listed
   only `2026-07-28` and served the rest through its legacy leg. Both
   contain `2026-07-28`.
5. **2026-07-28 JSON replies add `Cache-Control: no-cache, no-transform`.**
   2025-era event-stream replies have exactly the old headers.
6. **SDK-written JSON escapes `<`, `>`, `&` inside strings** (`>=` in a
   validation message is `>=` on the wire). Decoded values are
   identical. The gate's and metadata bodies, written here, are not escaped.
7. **Malformed transport requests get the Go SDK's plain-text answers:** an
   `Accept` without `text/event-stream` is 400 (old: 406 with a JSON-RPC
   body); unparseable JSON is 400 `malformed payload: ...` (old: 400
   `-32700 Parse error: Invalid JSON`); a wrong `Content-Type` is 415 (old:
   not captured). No real client sends these.
8. **`arguments` that is not an object** (an array, a string) is the tool
   error `... Invalid input: expected object, received array`, Zod's own text
   for it. The old SDK may have refused such a request earlier with a
   JSON-RPC error; not captured. Absent or `null` arguments are `{}` in both.
9. **A gate database failure is a 500 with an empty body.** The old route
   rethrew to Next, whose 500 body was not checked.
10. **`get_prop` reads `your_forecast` in a second transaction**
    (`ops.ListForecasts`), because `ops.GetProp` does not return it; the old
    code read it in the same one. Its failure text is unchanged ("Failed to
    fetch prop"). Visible only under a race.
11. **Name matching** lowercases per rune as Go does, with JavaScript's one
    unconditional special case (U+0130) reproduced; JavaScript's final-sigma
    rule is not. Only exotic names could differ.
12. **`HEAD /mcp` with a valid token is 405 `Allow: POST`.** The old answer
    (Next's HEAD-as-GET into the SDK) was not captured; probably the same.
13. **`/mcp/`** is the router's JSON 404 (old: Next's 308 to `/mcp`). Not
    this package's path.
14. Unreachable in practice: a year above 9999 would format without
    JavaScript's `+0` year prefix; `-0` would print as `-0`.

## Security fixes after review (2026-11-28)

Deliberate departures, for DECISIONS.md.

15. **Every tool checks its own scope where it runs, read tools too, before
    validating its arguments and before any operation** (`tools.handler`).
    Refusal: an `isError` result, "This needs the haruspex:write scope.
    Reconnect and grant it." (the old write backstop, word for word) or
    "This needs the haruspex:read scope. Reconnect and grant it." (the old
    read tools had no backstop; same sentence). Why: the HTTP challenge
    reads the body with encoding/json, which matches member names without
    regard to case and keeps the last duplicate, and fails on data after the
    value (so the old challenge skipped such a body); the SDK matches names
    exactly and reads only the first value, ignoring what follows.
    A body such as `{"name":"get_prop","Name":"create_prop"}` or a request
    followed by more data named one tool to the challenge and another to the
    SDK, and before this fix a **write-only token could run any read tool**
    that way (the write tools' backstop covered the other direction).
    `TestEveryToolEnforcesItsScopeWhateverTheBody` drives both tokens
    through the real stack with normal bodies, names differing in case
    (params and method), data after the value, and batches mixing allowed
    and refused calls, against the real operations behind a recording
    wrapper: the refused tool's operation never runs and nothing is written.
    With the check limited to write tools again, six of its cases fail.
    Order change: the old write backstop ran after validation, so a
    read-only token calling `create_prop` with bad arguments used to see
    the validation text, and now sees the scope refusal. Visible only when
    the 403 challenge did not answer, which for a well-formed request it
    does.
16. **The 403 challenge parses strictly** (`confidentToolCalls`): it
    answers only for calls it can read one way, and passes anything else to
    the SDK unchallenged, where item 15 is the authority. Passed on: a body
    that is not valid UTF-8 or not exactly one JSON value; a message or its
    params with two names equal but for case (or exactly equal), a non-ASCII
    member name, or `jsonrpc`/`id`/`method`/`params`/`name` in another case;
    anything that is not a well-formed `tools/call` request. A well-formed
    request is challenged exactly as before (`TestPerToolScopeChallenge`
    unchanged).
17. **Bounds.** Validation collects at most 101 issues (stopping before it
    builds another path or message), lists the first 100, and ends with
    ", …" if there were more; the text is capped at 8 KiB, cut at a whole
    issue (", …" again). Array arguments (`options`, `outcomes`) may have at
    most 1000 items, checked before any item: past that the one issue is
    Zod 4's own text for `.max`, "options: Too big: expected array to have
    <=1000 items" (Zod 4 too reports only the size when an array is too
    long). The old schemas set no array maximum; the only one in the old
    code is the core's 20 options, enforced by the core with its own
    message, which a schema bound of 20 would have replaced, so 1000 is a
    generous fixed bound. None of the 132 vectors comes near a cap (at most
    10 issues, 530 bytes); none was changed and no cap had to be raised.
    The listed schemas are unchanged (no `maxItems`: they stay
    byte-identical to the old ones). A JSON-RPC batch of more than 50
    messages is a plain-text 400 "JSON-RPC batch over the limit of 50
    messages" before the SDK sees it (the SDK set no limit, so a 4 MiB body
    could hold tens of thousands of calls); and each request's server
    refuses any `tools/call` past the 50th with JSON-RPC -32600 "Too many
    tool calls in one request: at most 50", in case the two parsers ever
    disagree on what a batch is. The body bound is unchanged: 4 MiB, 413.

## Added since the port

- `list_props` takes `forecasted` (boolean, optional): true keeps the props
  the caller has a forecast row on, false those they do not. It is a second
  read (`ListForecasts` for the caller, narrowed to the competition when one
  is named) made only when the argument is present, so every older call
  behaves exactly as before. `testdata/tools.golden.json` was edited by hand
  for it; `zod_vectors.jsonl`, which was captured from the old server, was
  not.

## Quirks reproduced on purpose

- `list_props` never returns options, even for a choice prop (Q1).
- `create_prop` says a private-competition prop "needs both" deadlines; the
  core does not enforce it (Q2). `text` is `min(1)` in the schema and 8
  characters in the core, so 1-7 characters is the core's field error (Q3).
- Gate order: scope floor before the user lookup; its challenge advertises
  only `haruspex:read` (Q4). Unknown `kid` is 401, an unreachable key set
  503 (from `auth`).
- `notify_members` defaults to false over MCP (the web form defaults true).
- Write tools' own scope refusal keeps the old text: "This needs the
  haruspex:write scope. Reconnect and grant it." (It now comes before
  validation, and read tools have one too: see below.)
- Every tool reads in the member view, site admins included; `resolve_prop`
  and `get_prop` answer "No prop N (or not one you can see)" for another
  reader's personal prop or a private competition the admin is not in;
  `create_prop` cannot find such a competition by id or name.
- Field errors flattened `field: message; ...` in the old collection order
  (text, category_id, forecasts_due_date, resolution_due_date, kind,
  options); "already has a resolution" gets ". Pass overwrite: true to
  replace it."
- Summaries verbatim, including "1 props (newest first); more exist, ...",
  "1 category" / "N categories", "N undecided suggestion(s) of M".
- Name resolution: a digit-only string is a name first, then an id; at most
  ten candidates then ", …"; the em dash in "— pass an id.".
- `list_categories` unordered, `list_competitions` name descending (Q21);
  the `personal-props` flag gates creation only (Q19); overwrite notes (Q20).
- Deadlines keep JavaScript `Date` precision: truncated to milliseconds
  before they reach the core.
- The unreachable "`<field>: "<value>" is not a date. ...`" text is kept.

## Inventory notes

No disagreement with integrations.md was found. It does not mention, and the
old code does: the 2026-07-28 list replies' `cacheScope: "private"`,
`ttlMs: 0`; `X-Accel-Buffering: no` on event streams; Zod's exact issue
wording (now pinned by `testdata/zod_vectors.jsonl`).

## Not verified (check after deploy)

Nothing here has met a real MCP client such as Claude; the Go SDK client
stood in for one, in both protocol eras. After deploy, against staging:

1. `curl -i https://staging.haruspex.fyi/.well-known/oauth-protected-resource/mcp`
   gives the five-member JSON, and `curl -i -X POST .../mcp` the 401 with the
   `WWW-Authenticate` above.
2. Claude Code connects (sign-in starts from the 401), lists six tools (seven
   for a site admin), and each tool works; a read-only grant prompts for more
   scope on `create_prop`.
3. claude.ai connects too (it may speak 2026-07-28).
4. Sentry and logs show no token, and no Info noise per request.
