# The mock-truth check

State on 2026-11-29. This is the third integration layer of DECISIONS.md 55:
the frontend's mock API (the MSW handlers in `web/src/mocks/`, which every
frontend test runs against) may not say anything the real server does not.
`types.gen.ts` (generated from Go, `make types-check`) and
`api/internal/api/wire_shapes_test.go` (real handler output against the Go
types) were the first two; neither looks at the mocks.

## Files

| File | What |
|---|---|
| `e2e/mock-truth.e2e.ts` | The spec: `CASES` (how to ask each real route), `EXCLUSIONS` (the one list of exceptions), and the tests |
| `e2e/support/mock-truth/mocks.ts` | Loads every mock module and handler, and `msw`'s `getResponse`, into the Playwright process; finds the refusals the mocks model |
| `e2e/support/mock-truth/routes.ts` | Reads the real route list; maps MSW patterns to Go patterns |
| `e2e/support/mock-truth/declared.ts` | Reads `web/src/api/types.gen.ts` with the TypeScript compiler API (nullability, optional members, maps) |
| `e2e/support/mock-truth/shape.ts` | The shape model and the comparison rules |
| `e2e/support/mock-truth/check.ts` | One request to each side, comparing two answers, the failure report |
| `e2e/support/seed.ts` | `Seed.mockTruth` (a user with a session) and `Seed.mockTruthRows` |
| `e2e/support/harness.ts` | `mockTruth` added to `SESSION_USERS` |
| `api/internal/api/routes_list_test.go` | `TestRouteListIsCurrent`: writes and checks the route list |
| `api/internal/api/testdata/routes.json` | The route list (56 routes, E1–E56) |

It runs inside the smoke suite: `E2E_APP_PORT=3200 E2E_IDP_PORT=3201 npx
playwright test` (or `npx playwright test e2e/mock-truth.e2e.ts` for this
spec alone; global setup still builds and seeds everything). It opens no
browser page: only Playwright's `request` contexts with the saved sessions.
It adds 58 tests to the suite and about 10 seconds. `MOCK_TRUTH_NOTES=1`
prints the notes (below) as well.

Verified on 2026-11-29: the whole suite, three runs in a row on ports
3200/3201, **128 passed, 2 skipped** (the two `fixme`s, F1 and F2 of
smoke.md), 0 failed, about 2.1 minutes each; nothing was left listening on
either port and no `haruspex-e2e-*` directory was left behind. Root `npx tsc
--noEmit` and `npx eslint e2e playwright.config.ts` are clean; `gofmt`,
`go vet` and `TestRouteListIsCurrent` pass for `api/internal/api`.

## How it works

### The real routes

The Go mux cannot list its patterns, so the smallest machine-readable list
was added on the Go side, without touching any handler:
`TestRouteListIsCurrent` parses every non-test file under `api/internal`
and `api/cmd` with `go/ast` and collects every `route(mux, "METHOD",
"/path", ...)` call in package `api` and every `mux.HandleFunc` /
`mux.Handle` whose pattern (a literal, or a string constant of its package)
is under `/api/v1` (that picks up `auth`'s E51–E55 and `notify`'s E56). A
registration on `mux` whose pattern it cannot read fails the test instead of
being skipped. Each route of package `api` is then looked up on a real mux
built by `api.Register`, which must answer with exactly the listed pattern.
The result is compared with `testdata/routes.json`; when they differ the test
fails, naming the routes added and removed, and says how to regenerate:

```
cd api && UPDATE_ROUTE_LIST=1 go test ./internal/api -run TestRouteListIsCurrent
```

So a route added in Go cannot reach the main branch without reaching the
list (once `go test ./internal/api` runs in CI), and the list then fails this
check until the route has a mock handler. Parsing `API.md` instead was
rejected: it is written by hand, and a route added to Go but not to the
contract would never be noticed. On top of that, the spec requests every
listed route on the running server, so a route that is listed but answers
from the router (404 `Not found`, or 405) fails too.

### The mocks, imported

Every `*.ts` in `web/src/mocks` (but `server.ts`, which only wraps
`msw/node`) is imported, and every exported function named `*Handlers` is
called with no arguments. Those handlers, plus any handler of
`defaultHandlers` that none of them made, are the handlers compared: 57
today (56 routes; E1 is answered by both `sessionHandlers` and
`competitionsHandlers`). A new handler in an existing factory, or a new
factory, is compared the next run; a factory that cannot be called without
arguments fails with a message.

**The two `node_modules`.** The e2e code resolves the root `node_modules`,
which has no `msw`; the mocks need `web/node_modules`. The mocks are
imported by file URL at run time, so Node resolves *their* `import ... from
"msw"` from their own directory (`web/node_modules/msw`), and the check
loads `getResponse` from the same file (`createRequire` on
`web/package.json`), so there is one `msw` instance. Playwright's loader
compiles the `.ts` on the way in; the mocks import the API types only with
`import type`, which compiles away, so web's `@/` alias never has to resolve
in this process. Because the imports use computed paths, the root `tsc` does
not follow them into `web/` (it would resolve `@/` to the repository root);
the few members used are typed by small interfaces in `mocks.ts`. Nothing
was installed at the root and nothing in `web/` was hand-copied.

A handler is invoked directly: `getResponse([handler], request)`. Each
handler is identified by its factory, position, method and path, so the same
handler asked in two worlds (signed in, signed out) counts as one.

### Cases

`CASES` maps each real route (`"GET /props/{prop_id}"`) to one or more
requests: the session (`mockTruth`, `admin`, or `anonymous`), path
parameters by the Go pattern's names, query, body. The real server's ids are
not the mocks' fixture ids, so a value may be `split(real, mock)`: "the
competition the reader is in" is the seeded competition on one side and
fixture competition 2 on the other. Mock ids are read from the fixture
modules by path (`mockNumber(mocks, "fixtures.competitions.private.id")`), so
a renamed fixture fails loudly. A case may name a `world`: E1, E40 and E51
are also asked signed out, against `sessionHandlers({ user: null })`.

For each case: one request to the real server (a fresh request context with
the session's saved cookies, so the impersonation cookie of E52 or the
sign-out of E54 never reaches anything else), and the same request to every
mock handler for that route. Writes carry `Content-Type: application/json`
and the app's `Origin` (API.md §1.4). There are 70 cases.

It also asks what a frontend test would get: the first handler of
`defaultHandlers` to answer must be one for that route (a handler of another
route answering first would hand a page the wrong shape).

### What is compared

Status first; if the statuses differ that is the finding, with both bodies.
Then both bodies empty, or both JSON, and the JSON **shape**, not the values:

- **Kinds.** Each position holds the same set of JSON kinds (string, number,
  boolean, object, array) on both sides, null aside.
- **Arrays** are compared by the union of their elements' shapes (`[{a: 1},
  {a: null}]` says "`a` is a number or null").
- **Objects** have the same keys. A key only the real server sends is allowed
  where `types.gen.ts` marks the member optional (only `ErrorBody.fields?`);
  a key only the mock sends never is. A map (`ErrorBody.fields`, `{ [field:
  string]: string[] }`) compares its values, not its keys, which are data.
- **Error envelopes.** For an error the mocks model, `error.code` and
  `error.message` must also be *equal*: they are contract strings (API.md
  §1.2), the frontend shows the message verbatim, and a frontend test that
  asserts the mock's message would otherwise assert something the server
  never says. The three refusals the mocks model are compared this way: E3's
  404 "Competition not found", E40's signed-out 401 "Unauthorized", E56's 400
  "This unsubscribe link is not valid.".

### The null rule

A member that is null on one side and never null on the other is allowed
**only where `types.gen.ts` declares it `| null`**. Honouring the generated
types was chosen over "the seed and the mocks must each show both forms",
because the latter would demand a seeded row and a fixture for every
nullable member of every type (dozens), most of which say nothing about the
contract, while the generated types are already the contract (generated
from Go and checked against real output by `wire_shapes_test.go`).

How the declaration is found without a table of "endpoint → type": every
response object carries every member of its type (API.md §1.8), so an
object's key set identifies its interface. `declared.ts` flattens each
interface's `extends`; a candidate has every key as a member and every
required member as a key. Once an object is identified, its members'
declared types carry down (an `options` member declared
`PropOptionSummary[]` makes each element a `PropOptionSummary`). Where
several interfaces have the same keys, they are always a response and a
request body (`RoleResponse` and `MemberRoleUpdate`, both `{role}`;
`EnabledResponse`, `FeatureFlagUpdate`, `NotificationPreferenceUpdate`, all
`{enabled}`), and the rule takes the most permissive declaration; the
message names the one used. Where nothing is declared (the top of a body, or
an object no interface matches) a one-sided null is a mismatch.

### Gaps and notes

What cannot be compared is reported, never passed silently.

A **gap fails the check**: the mock shows an object (or a list of them)
where the real server only ever sent `[]` or `null`, so the mock's shape
there is unchecked; or both sides only send `[]`/`null` where the
declaration is an object. A gap is closed if any other case of the same
route compared that position for the same handler (E51's signed-out case has
`user: null` on both sides; the signed-in case compares `user`). The fix is
seed rows that make the real server fill it in, or a `"path"` exclusion with
the reason.

A **note does not fail** (it is a test annotation; `MOCK_TRUTH_NOTES=1`
prints them): the same for a primitive (a `number | null` the real server
only ever sends as null), or the mock saying *less* than the real server (a
list the mock leaves `[]` while the real server sends elements, a member the
mock only ever sends as null), which cannot make the mock say something
false. Today's notes are of these kinds, for example: the mocks never show a
username or picture URL, option forecasts or averages; E26's and E25's mock
choice options are `[]`; E47's mock `forecast_scores[].options` is `[]`.

### Coverage checks

- **Routes.** Every mock handler must map to a real route (its MSW pattern
  and the Go pattern equal with every wildcard written `{}`; a literal
  segment matches only the same literal). One that does not is asked of the
  real server anyway, and the report says what it answered (normally 404
  `Not found` from the router, as opposed to a handler's own NOT_FOUND, which
  always has its own message). Every real route must have a mock handler, or
  a `"no mock"` exclusion. Every route must have a case. A stale exclusion
  (unknown route, a "no mock" route that has a mock, a path no answer has)
  fails.
- **Refusals.** Every `apiError(status, "CODE", "message")` with literal
  arguments in `web/src/mocks` (found with the TypeScript compiler API) must
  be produced by some case's mock answer, so a refusal added to a mock is
  compared with the real server. (`failEndpoint`, which tests use to build
  their own refusals, takes variables and is that test's business.)

## Writes, and order

Every write goes to a row seeded for this check (`Seed.mockTruthRows`): a
private competition whose admin is `mockTruth` (a new session user) with two
forecasters, props of each kind in each state (open, forecast, resolved with
notes, a choice resolved with outcomes, one to edit, delete, rename options,
resolve, unresolve, delete a resolution of), a personal prop of
`mockTruth`'s, two more private competitions (rename, delete), users to add,
remove, promote and deactivate, suggestions (all already decided) and two
flag rows. The competitions are private and nobody else is a member, so no
other spec sees them. Two things another spec would have seen were handled:

- `suggest-prop.e2e.ts` expects its own suggestion to be the only one left
  to review. The seed therefore has no pending suggestion (the one E39
  rejects starts out accepted), and E38's case has an `after` step that marks
  the suggestion it just created as decided, through the owner connection.
  Found on the first full run, which failed there.
- E52's impersonation cookie and E54's sign-out stay in that case's own
  request context.

## Exclusions

| Route | What | Why |
|---|---|---|
| `POST /announcements` (E49) | answers not compared | publishing needs Pub/Sub, which the harness deliberately does not configure; the real server can only answer 500 "Failed to queue the announcement" here, while the mock models success. The request is still made, so a missing route still fails. `wire_shapes_test.go` checks `AnnouncementResult` against the handler with a recording publisher |
| `POST /users/{user_id}/email` (E50) | answers not compared | the same: 500 "Failed to send email" |

No route lacks a mock, and no position is excluded.

## Mismatches found

1. **E2 `GET /competitions/writable`: the mock sent `role` and
   `can_add_props`, which the real server never sends.** The default list
   was `[fixtures.private]`, a `CompetitionWithRole`, served as is; the real
   server returns plain `Competition` rows. Fixed in
   `web/src/mocks/competitions.ts`: one `plainRow` cuts every row E2 and E3
   serve down to the `Competition` members (E3 already did this inline), so a
   test that passes fixture competitions to `writable` gets plain rows too.
   `npm run typecheck`, `npm run lint` (0 errors; the 5 existing
   `react-hooks/incompatible-library` warnings) and `npm test` (85 files, 996
   tests) pass in `web/`.

The real server was not found wrong anywhere.

## Proof that it bites

With the mocks broken on purpose (then restored):

| Breakage | Failure |
|---|---|
| `vProp`'s `prop_notes` renamed `prop_note` (builders.ts) | E14, E15, E20, E24, E25, E26: `- $[].prop_note: the mock sends the key "prop_note" (null); the real server never does (it sends the keys prop_id, prop_text, prop_notes, …)` and `- $[].prop_notes: the real server sends the key "prop_notes" (null or string (e.g. "How it settles: the seed says so.")); the mock never does` |
| `vForecast`'s `forecast` made the string `"0.7"` | E20: `- $[].forecast: the real server sent number (e.g. 0.3); the mock sent number (e.g. 0.9) or string (e.g. "0.7")`; E25: `- $[].user_forecast: the real server sent number (e.g. 0.6); the mock sent string (e.g. "0.7")` |
| the categories handler dropped | `GET /api/v1/categories (registered in api/internal/api/categories.go) has no mock handler: …`, and that route's test: `no mock handler answers this route` |
| a handler for `GET /props/:id/history` added | `mock handler GET */api/v1/props/:id/history, from propsHandlers() in web/src/mocks/props.ts: the real server registers no GET route with this path …; asked GET /api/v1/props/2147483000/history as a site admin, it answered 404 Not found from the router (no route has this path)` |
| `user_name: null` in `vCompetitionMember` | E7: `- $[].user_name: the mock sent null here and the real server never did (the real server sent string (e.g. "E2E Mock Truth")); types.gen.ts declares VCompetitionMember.user_name: string, which is not nullable` |
| E3's 404 message changed to "No such competition" | E3: `- $.error.message: the real server's error message is "Competition not found"; the mock's is "No such competition"` |
| (in the spec) E46 pointed at a competition with no scores | a gap: `- $.overall_scores: the real server only ever sent [] here, so the mock's elements (an object with keys user_id, user_name, score) are never checked` |

And on the Go side, with one route removed from `routes.json`:
`testdata/routes.json is stale. registered, not in the file: GET
/api/v1/categories (internal/api/categories.go)`.

## Adding things

- **A mock handler for an existing route**: nothing to do; it is compared.
- **A refusal in a mock** (`apiError(...)`): add a case whose request makes
  the mock answer it.
- **A route in Go**: regenerate `routes.json`; add the mock handler, a case
  (seed rows in `seedMockTruth` if it writes), and run the suite.
- **An exception**: one entry in `EXCLUSIONS`, with the reason. If the real
  server is wrong, name the finding there and fix the server separately;
  never bend the mock to a server bug or the server to the mock.

## Not done, and limits

- CI runs this check as part of the smoke suite (the Smoke job of
  `.github/workflows/pr-checks.yml`). `go test
  ./internal/api` keeps `routes.json` current wherever Go tests run.
- `docs/rewrite/notes/smoke.md` still lists the suite as 70 tests and does
  not mention this spec or the `mockTruth` session; not this task's file.
- Request bodies are not checked: the mocks ignore most bodies, and what the
  frontend sends is held by `types.gen.ts` and the browser write flows.
- Only `/api/v1`. A mock for anything else fails with "extend the check".
- Data-dependent answers other than `apiError` refusals (E15/E32/E33/E37's
  `null` for an unknown id) are compared because cases ask for them, not
  because the check discovers them.
- Values are not compared (beyond error codes and messages, and what a case's
  `same` projects, such as whether a held-back average is given): dates are
  strings on both sides, but their format is the business of the Go tests.
