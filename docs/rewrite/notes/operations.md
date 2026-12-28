# Operations task (first slice): running note, and the pattern to copy

## State (2026-11-28)

DONE for this slice: E1–E13 (competitions, members) and E30 (categories),
with store, ops, handlers, wiring, the type generator, and tests. From `api/`:
`gofmt -l .` prints nothing, `go build ./...`, `go vet ./...` and
`go test -count=1 ./...` pass (also `-race` for `ops`, `api`, `cmd`). The
database tests RAN (Docker up): 350 passing tests and subtests in `ops`, `api` and `cmd`, 0 skipped.

Everything below "The pattern" is binding for the two tasks that add the
remaining domains. Copy it; do not invent a second way.

---

## The pattern

### 1. Layers and what each may contain

| Package | Contains | Never contains |
|---|---|---|
| `internal/store` | SQL. One file per table or view. Functions take `db.Querier`, return typed rows. | Who may do what. Messages. JSON tags. |
| `internal/ops` | `Service` and one method per operation; the wire types; every rule and every message. | SQL text. `net/http`. |
| `internal/api` | One handler per endpoint: parse path/query/body, call ONE `ops` method, return the result. | Rules, messages (except the three generic ones), SQL. |
| `internal/ops/opstest` | The test harness (a real `Service` on `testdb`, `FakeNotifier`, a settable clock). | Anything production imports. |

`ops` imports `store`, `db`, `rules`, `notify`. `api` imports `ops` and
`httpx`. `store` imports `db` only. `ops` must not import `httpx` or `auth`
(both import `ops`).

### 2. `ops.Service`

```go
type Options struct {
    Pool     *db.Pool          // app_user pool: row-level security applies
    Notifier Notifier          // see below; nil tolerated by operations that do not notify
    Now      func() time.Time  // default time.Now
    Config   Config            // {AppBaseURL}; add fields as operations need them
    Log      *slog.Logger      // default slog.Default()
}
func New(o Options) *Service
func (s *Service) Wait()       // waits for notifications still running after an operation returned
```

Need another long-lived dependency (E44/E45 need `*notify.Preferences`,
i.e. `notifier.Prefs`)? Add a field to `Options` and to `Service`, set it in
`cmd/haruspex/routes.go` `Deps.fill`, and in `opstest.NewWithNotifier`.

`ops.Notifier` is an interface listing the `*notify.Notifier` methods
operations call (all five, so the fake does not change again):
`MemberAdded`, `PropAdded` (no error: a failed mail never fails the
operation), `ManualEmail`, `Announce`, `AnnouncementAudienceSize` (report).

An operation is a method:

```go
func (s *Service) AddCompetitionMember(ctx context.Context, caller *Caller, competitionID int64, in MemberAdd) (*CompetitionMember, error)
```

- First parameter `ctx`, second the `*Caller` (nil = anonymous; every method
  on it is nil-safe), then path ids, then the body type.
- Returns the wire type (or a slice, never nil: `[]`), or just `error` where
  the old operation returned nothing (the endpoint is then 204).
- Every refusal is an `*ops.Error` built with `Unauthorized` / `NotFound` /
  `Validation` / `Database` and the EXACT old message. Never invent a
  message; never pass a driver error's text to the client.
- The doc comment names the endpoint and the old function, and says "TRAP"
  for every quirk reproduced on purpose.

### 3. Transactions, row-level security, errors

```go
err := s.withRLS(ctx, caller, func(tx pgx.Tx) error { ... })   // ONE transaction, as the caller (or nobody)
if err != nil { return s.failure(ctx, operation, "Failed to …", err) }
```

- `withRLS` is `pool.WithRLS(ctx, db.User(callerID) | db.Nobody, fn)`.
  Anonymous callers run as nobody; that is the old `withRLS(undefined)`.
- **One transaction per operation.** Exceptions must be deliberate and said
  in the doc comment. Here: `DeleteCompetition` uses two (count, then
  delete), because the old code did. `ListCategories` uses none: it queries
  the bare pool (`store.ListCategories(ctx, s.pool)`), as the old code used
  the bare `db` handle for tables with no row-level security (`users`,
  `categories`, `feature_flags`).
- **A refusal inside `fn` is returned as the error**, which rolls the
  transaction back. That is the old `withRLSAction`. Checks the old code made
  inside the transaction are made inside `fn`, in the same order.
- **`s.failure(ctx, operation, message, err)`** is the old `catch` block: an
  `*ops.Error` passes through; anything else is logged with the operation's
  name and becomes `Database(message)` with the cause attached (the cause is
  for logs only). So "a refused INSERT becomes DATABASE_ERROR"
  (operations.md §1 item 14) needs no code: the row-level-security `WITH
  CHECK` failure, the CHECK, the trigger and the foreign key are all just
  errors from `fn`.
- **Where the old code gave one database refusal its own message**
  (`createProp`'s "A proposition with this text already exists",
  `updatePropOptions`' constraint name; `updateUser`'s duplicate email was
  one until E34 stopped writing email), test
  for it before `failure`: `if db.IsUniqueViolation(err) { return
  Validation("…") }` or `db.AsViolation(err)` for the constraint name. The
  old substring match on "duplicate" is a unique violation. None of E1–E13
  has such a case.
- **Silent no-ops** (item 13): `store` writes return the row count. An
  operation the old code made check it turns zero into `NotFound`; one the
  old code did not check ignores the count and returns success. Decide per
  operation from operations.md, never "fix" it. (`UpdateMemberRole` ignores
  it, as before.)
- **Go checks vs database checks**: reproduce the old split exactly. If the
  old code checked `is_admin` in JavaScript, check `caller.IsAdmin()` in Go
  before the query; if it relied on a policy, do not add a Go check.

### 4. Side effects after the commit

```go
s.after(ctx, "competition.member_added", func(ctx context.Context) { s.notifier.MemberAdded(ctx, notice) })
```

`after` runs it in a goroutine with a context that outlives the request, and
recovers a panic. Call it only after `withRLS` returned nil. Tests call
`svc.Wait()` before asserting. There is no `revalidatePath`: API.md lists
what the frontend invalidates.

### 5. The view (`rls` / `member`)

`ops/views.go`: `visibility(caller) store.Visibility`. It is the ONE place
`caller.EffectiveView()` is read. THE RULE (stated in full on `visibility`):
a bearer caller has the member view on EVERY read and before EVERY write,
and what the view hides answers exactly as a missing id does. A read passes
`visibility(caller)` to its store function, which adds the narrowing
`WHERE`; an operation scoped to one competition calls
`competitionInView(ctx, tx, caller, id)` first and uses the id it returns;
one scoped to one prop calls `propInView` (or reads the prop with the view).
A new operation that takes a competition id or a prop id, in its path OR its
body, must do one of these; `store.Visibility{}` is right only for something
with no competition or prop behind it. See "Security fixes after review" and
"The member view on competitions and members" below for the per-operation
answers.
`store.ListCompetitions` shows the SQL shape for
competitions (`sqlArgs.competitionVisible`); `v_props` adds, under
`vis.MemberView` (`sqlArgs.memberVisible`):
personal props only where `user_id = vis.UserID`, and competition props only
where the competition is public or `vis.UserID` has a membership row
(`memberVisible` in `lib/core/props.ts`). A nil `UserID` (anonymous) matches
no membership and no owner.

### 6. Types (`ops/types_<domain>.go`)

- One file per domain. Go type name = the API.md §3 name = the TypeScript
  name (`CompetitionCreate`, not `CreateCompetitionInput`).
- `json` tags are the API.md member names. Responses: every member always
  present, so no `omitempty`; nullable = pointer; `time.Time` for datetimes.
- Each file registers its types: `func init() { registerTypes("3.3
  Competitions and members", Competition{}, …) }` (the section string must
  start with the API.md section number; output is ordered by it). Enums are
  string types with `Values() []string`. A different TS name:
  `registerTypeAs`.
- Row → wire: a small `xFromRow(store.X) X` function at the bottom of the
  types file.
- **Timestamps**: `store` scan helpers convert every `time.Time` to UTC
  (pgx returns the session zone), so `encoding/json` writes
  `2026-11-27T12:34:56.789Z`. Do this in every scan function.
- **Numbers** (API.md §1.9): cast in SQL (`AVG(x)::float8`, `count(*)` scans
  into `int64`; for `numeric` columns select `col::float8` and scan
  `*float64`). A numeric string in a response is a bug.
- **Request members, one rule read by both the handler and the generator:**
  `omitempty` in the json tag means "may be absent". No `omitempty` =
  required.
- **Absent vs null**: `ops.Optional[T]` (`Set`, `Null`, `Value`; helpers
  `Some`, `Null`, `Ptr()`), ONLY where API.md §1.8 says absent and null
  differ (PATCH bodies, E4's dates, E27 `notes`). Everywhere else an optional
  nullable member is `*T` with `omitempty`. `httpx.DecodeJSONMembers` is not
  used for this; do not mix the two approaches. `Optional.column()` converts
  to `store.Column[T]` for partial INSERT/UPDATE. Tag an Optional whose type
  does not include null (`name` in a PATCH) `ts:"nonnull"`.
  E27 `voided` ("absent = false, null is an error with its own message") is
  an `ops.VoidedFlag` checked in the operation; it is tagged
  `ts:"nonnull,acceptnull"`, so the handler lets null through and the
  TypeScript still says `voided?: boolean`.
- **The `ts` tag vocabulary.** A comma-separated list; `cmd/gentypes`
  refuses an unknown word and a word that changes nothing. Both it and
  `decodeBody` parse the tag with `ops.ParseTSTag`. Full text on
  `render` in `cmd/gentypes/gen.go`; the decisions in `notes/types.md`.

  | Word | Generated TypeScript | `decodeBody` (internal/api) |
  |---|---|---|
  | `nonnull` | an `ops.Optional[T]` is `T`, not `T \| null` | refuses `null` with the generic 400, unless `acceptnull` is there too |
  | `acceptnull` (with `nonnull`) | nothing | lets `null` through to the operation; E27 `voided` |
  | `required` | no `?` although the field is `omitempty` | nothing: the member may still be absent, so the operation answers its absence (E16 `text`, E22 `forecast`) |
  | `nullable` | adds `\| null` | lets `null` through (a slice already accepts it); E27 `outcomes`, where the contract allows `null` |
  | `key=NAME` | names a map's index: `{ [NAME: string]: T }` | nothing |

  Only E5, E16, E27 and the other `decodeBody` endpoints read the tag at
  run time; E17, E22 and E34 decode with `httpx.DecodeJSONMembers` and never
  look at it.
- **Doc comments travel.** The generator copies each registered type's Go
  doc comment, and each field's, into `types.gen.ts`, rewriting a field's Go
  name to its member name in backticks. Write them for a frontend reader
  too.
- **Timestamps must be named for the client.** The frontend revives a
  response member into a `Date` by name (`isDateKey` in
  `web/src/api/dates.ts`: ends in `_at` or `_date`, or is `as_of` or
  `start`). The generator refuses a `time.Time` member with any other name
  and a string member with such a name.
- The endpoints where the old code inspected raw keys (E17 `kind`, E22, E34)
  still need the member names: for those the handler may call
  `httpx.DecodeJSONMembers` itself and pass `Members` to the operation. That
  is the only sanctioned use.

### 7. Handlers (`api/<domain>.go`)

```go
func registerCompetitions(mux *http.ServeMux, h *Handlers) {
    route(mux, "GET", "/competitions/{competition_id}", h.getCompetition)
}
func (h *Handlers) getCompetition(_ http.ResponseWriter, r *http.Request, caller *ops.Caller) (any, error) {
    id, err := pathID(r, "competition_id")
    if err != nil { return nil, err }
    return h.svc.GetCompetition(r.Context(), caller, id)
}
```

Add `register<Domain>(mux, h)` to `api.Register`. `route` does the rest:

- gets the caller from `httpx.CallerFrom`;
- result → 200 with the value as the whole body; `noContent` → 204; error →
  `httpx.WriteError` (401 without a caller, 403 with one, for UNAUTHORIZED);
  a nil slice is written `[]`;
- re-checks a bearer caller's scope (GET/HEAD: `haruspex:read`; anything
  else: `haruspex:write`). The real gate is `auth.Service.Middleware`, which
  already refused the request with the `WWW-Authenticate` challenge; this is
  a backstop with the same status, code and message.
- `pathID`: a path id must match `^-?[0-9]+$` and fit int4, else 400
  VALIDATION_ERROR "Invalid request parameters".
- `decodeBody(w, r, &in)`: `httpx`'s rules (one JSON object, 1 MiB, wrong
  type → 400 "Invalid request body"), plus: a required member missing → the
  same 400; `null` for a member whose type does not include null → the same
  400. At every depth: the same two rules hold in every object of the body
  decoded into a struct, and such an object may not be a `null` array
  element (DECISIONS.md, 83). Before any of that, `httpx.DecodeJSONBody`
  (behind `DecodeJSON` and `DecodeJSONMembers` too) refuses with the same
  400 a body, or an object in it decoded into a struct, with two member
  names equal ignoring case or a name that matches a field only ignoring
  case, so an exact-name check always sees what `encoding/json` stores.
- Scalars are wrapped (`ops.CountResponse`, `ops.RoleResponse`; add
  `IdResponse`, `EnabledResponse`, `PropCreated` to `types_shared.go`).
- Query parameters: write `queryInt`/`queryBool` helpers in `api.go` beside
  `pathID` when the first endpoint needs them (none of E1–E13 has any);
  wrong type or missing-required → 400 "Invalid request parameters"; unknown
  `sort`/`order` → 400 "Unknown sort key", from an allow-list in `store`
  (see `store.CompetitionOrder`).
- E18, E21, E22 anonymous → 401 "You've been signed out. Sign in again to
  send this." (API.md §4 preamble); put that check in the operation.

### 8. Tests

- `ops` tests are in package `ops_test`, one file per domain, on
  `opstest.New(t)` (fresh database per top-level test; subtests share it).
  Seed and assert through `env.DB.Owner`; the service runs on `env.DB.App`.
- Port every old test under its old name as `t.Run("<old name>", …)`,
  "SURPRISE" ones character for character.
- A SURPRISE about a request member the typed input cannot carry
  (`created_by_user_id`, `is_private` in an update) is ported in the `api`
  test file, where a body can send it; leave a comment in the `ops` test
  saying where it went.
- One caller-matrix table test per operations.md §4.x table
  (`matrix_test.go`): a row per operation, a cell per caller kind, each cell
  the exact `CODE: message` or `ok[:detail]`, a fresh fixture per cell.
- `api` tests (package `api_test`, `helpers_test.go`): one success and the
  main refusals per endpoint; `wantMembers` pins the exact JSON member set,
  `wantError` the exact envelope, `wantUTC` the timestamp form. Callers are
  injected with `httpx.WithCaller`; `bearer_test.go` has the real gate
  (`newGate`: cross-site check + `auth` middleware + a stand-in key server)
  for anything that must be seen through it.
- Notifications: `env.Notifier` (`*opstest.FakeNotifier`) records calls and
  can panic or fail; `opstest.RealNotifier(d)` gives the production notifier
  with a `notify.Recording` publisher when the event itself is under test.

### Worked example: E11 `POST /competitions/{competition_id}/members`

1. **store** (`competition_members.go`, `users.go`, `competitions.go`):
   `MemberRole`, `GetActiveUserContact`, `InsertCompetitionMember`,
   `GetCompetition`. Plain SQL, no decisions.
2. **types** (`types_competitions.go`): `MemberAdd{UserID int64
   "user_id"; Role CompetitionRole "role"}` (both required: no `omitempty`),
   `CompetitionMember`, registered; `competitionMemberFromRow`.
3. **ops** (`competition_members.go`, `AddCompetitionMember`): anonymous →
   `Unauthorized("You must be logged in")`. Then in ONE `withRLS`: non-admin
   → read own role → `Unauthorized("Only competition admins can add
   members")`; load the active target → `NotFound("No active user found with
   that ID")`; already a member → `Validation("User is already a member of
   this competition")`; insert; read the competition. Any other error →
   `failure(…, "Failed to add member", err)`: that single line is what makes
   a public competition (trigger), an unknown competition (foreign key) and a
   bad role (CHECK) all come back as the old generic DATABASE_ERROR. After
   the commit, if the competition is private: `s.after(…
   s.notifier.MemberAdded(ctx, notice))`.
4. **api** (`competition_members.go`): `pathID`, `decodeBody`, call, return
   the row (200).
5. **tests**: `ops/competition_members_test.go` ports the two "against the
   database" tests with the real notifier, the refusals block, and adds the
   fake-notifier cases; `matrix_test.go` has its two rows;
   `api/competition_members_test.go` `TestE11AddMember` checks statuses in
   check order, the body errors, the member names, and that the add survives
   a notifier that panics.

---

## Status table

| # | Endpoint | `ops.Service` method | `store` functions | Tests (ops / api) | Status |
|---|---|---|---|---|---|
| E1 | GET /competitions | `ListCompetitions` | `ListCompetitions`, `MembershipsOfUser` | `competitions_test.go` TestGetCompetitions, matrix / `TestE1ListCompetitions`, `bearer_test.go` | done |
| E2 | GET /competitions/writable | `ListWritableCompetitions` | same | TestGetWritableCompetitions, matrix / `TestE2…` | done |
| E3 | GET /competitions/{id} | `GetCompetition` | `GetCompetition` | TestGetCompetitionById, matrix / `TestE3…` | done |
| E4 | POST /competitions | `CreateCompetition` | `InsertCompetition`, `InsertCompetitionMember` | TestCreateCompetition, matrix / `TestE4…` | done |
| E5 | PATCH /competitions/{id} | `UpdateCompetition` | `MemberRole`, `GetCompetition`, `UpdateCompetition` | TestUpdateCompetition, matrix / `TestE5…` | done |
| E6 | DELETE /competitions/{id} | `DeleteCompetition` | `CountPropsInCompetition` (`props.go`), `DeleteCompetition` | TestDeleteCompetition, matrix / `TestE6…` | done |
| E7 | GET …/members | `ListCompetitionMembers` | `ListCompetitionMembers` (`v_competition_members.go`) | `competition_members_test.go` TestGetCompetitionMembers, matrix / `TestE7…` | done |
| E8 | GET …/role | `GetCurrentUserRole` | `MemberRole` | TestGetCurrentUserRole, matrix / `TestE8…` | done |
| E9 | GET …/member-count | `GetMemberCount` | `CountCompetitionMembers` | TestGetMemberCount, matrix / `TestE9…` | done |
| E10 | GET …/eligible-members | `ListEligibleMembers` | `MemberRole`, `ListUsersNotInCompetition` (`users.go`) | TestGetEligibleMembers, matrix / `TestE10…` | done |
| E11 | POST …/members | `AddCompetitionMember` | `MemberRole`, `GetActiveUserContact`, `InsertCompetitionMember`, `GetCompetition` | TestAddCompetitionMember*, matrix / `TestE11…` | done |
| E12 | DELETE …/members/{user_id} | `RemoveCompetitionMember` | `MemberRole`, `CountCompetitionAdmins`, `DeleteCompetitionMember` | TestRemoveCompetitionMember, matrix / `TestE12…` | done |
| E13 | PATCH …/members/{user_id} | `UpdateMemberRole` | `MemberRole`, `CountCompetitionAdmins`, `UpdateCompetitionMemberRole` | TestUpdateMemberRole, matrix / `TestE13…` | done |
| E30 | GET /categories | `ListCategories` | `ListCategories` (bare pool) | `categories_test.go` / `TestE30…` | done |
| E14 | GET /props | `ListProps(ctx, caller, competitionIDs, userIDs []NullableID)` | `ListProps` (`v_props.go`) | `props_test.go` TestGetProps, TestPropVisibilityUnderRowLevelSecurity, `props_matrix_test.go` / `TestE14…`, `bearer_props_test.go` | done |
| E15 | GET /props/{id} | `GetProp` (nil, nil = the contract's `null`) | `GetProp`, `ListPropOptions` (`v_prop_options.go`), `OptionAverages`, `UserOptionProbabilities` (`forecast_options.go`) | TestGetPropById, matrix / `TestE15…` | done |
| E16 | POST /props | `CreateProp` | `FeatureEnabled` (`feature_flags.go`, bare pool), `GetCompetition`, `MemberRole`, `InsertProp`, `InsertPropOptions` | TestCreateProp*, TestWhoMayCreateAProp, TestCreatePropAnnounce*, matrix / `TestE16…` | done |
| E17 | PATCH /props/{id} | `UpdateProp(…, in PropUpdate, members []string)` | `UpdateProp` (`props.go`) | TestUpdateProp, matrix / `TestE17…` | done |
| E18 | DELETE /props/{id} | `DeleteProp` | `DeleteProp` | TestDeleteProp, matrix / `TestE18…` | done |
| E19 | PUT /props/{id}/options | `UpdatePropOptions` | `PropOptionIDs`, `UpdatePropOptionText` (`prop_options.go`) | `prop_options_test.go`, matrix / `TestE19…` | done |
| E20 | GET /forecasts | `ListForecasts(ctx, caller, ForecastFilter)`; `ParseForecastSort` | `ListForecasts`, `ParseForecastOrder` (`v_forecasts.go`) | `forecasts_test.go` TestListForecasts, `forecasts_matrix_test.go` / `TestE20…` | done |
| E21 | POST /forecasts | `CreateForecast` (returns the id) | `GetProp`, `InsertForecast` (`forecasts.go`) | TestCreateForecastRefusals, TestForecastDeadlineBoundaries, matrix / `TestE21…` | done |
| E22 | PATCH /forecasts/{id} | `UpdateForecast(…, in ForecastUpdate, members []string)` | `GetForecast`, `UpdateForecastValue` | TestUpdateForecastRefusalsAndNoOps, matrix / `TestE22…` | done |
| E23 | PUT /props/{id}/choice-forecast | `SaveChoiceForecast` (returns the id) | `GetProp`, `PropOptionIDs`, `UpsertChoiceForecastHeader`, `DeleteForecastOptions`, `InsertForecastOptions` | TestSaveChoiceForecast*, matrix / `TestE23…` | done |
| E24 | GET …/unforecasted-props | `ListUnforecastedProps` | `ListUnforecastedProps` (`v_props.go`) | TestForecastsGetUnforecastedProps / `TestE24…` | done |
| E25 | GET /props/with-forecasts | `ListPropsWithUserForecasts(ctx, caller, userID, NullableID)` | `ListPropsWithUserForecast` + the three option reads | TestGetPropsWithUserForecasts / `TestE25…` | done |
| E26 | GET /forecasts/recently-resolved | `ListRecentlyResolvedForecasts(ctx, caller, userID, limit)` | `ListRecentlyResolvedForecasts` | TestGetRecentlyResolvedForecasts / `TestE26…` | done |
| E27 | PUT /props/{id}/resolution | `ResolveProp` | `GetProp` (with the view), `MemberRole`, `PropOptionIDs`, `GetResolutionOfProp`, `InsertResolution`, `UpdateResolutionOfProp`, `DeleteResolutionOptions`, `InsertResolutionOptions` (`resolutions.go`) | `resolutions_test.go`, `resolutions_matrix_test.go` / `TestE27…`, `bearer_props_test.go` | done |
| E28 | DELETE /props/{id}/resolution | `UnresolveProp` | `GetProp`, `MemberRole`, `DeleteResolutionOfProp` | TestUnresolvePropRemovesAResolution, matrix / `TestE28…` | done |
| E29 | DELETE /resolutions/{id} | `DeleteResolution` | `GetPropOfResolution`, `MemberRole`, `DeleteResolution` | TestDeleteResolution, matrix / `TestE29…` | done |
| — | scoring | none (the view scores) | `v_forecasts.score::float8` | `scoring_test.go` TestScoresMatchRulesViewScore (view = `rules.ViewScore` within 1e-12) | done |
| E31–E50 | | | | | see "Third slice" below |

## Wiring (`cmd/haruspex`)

- `routes.go`: `Deps` gained `Publisher`, `Notifier`, `Ops`; `Deps.fill()`
  builds whatever is nil (no network or database call). `Routes` registers
  `notify`'s two handlers and `api.Register(mux, d.Ops)`.
- `main.go`: builds the Pub/Sub publisher itself so it can, after the server
  stops, `Ops.Wait()` then `publisher.Close()`; initialises Sentry.
- `sentry.go`: `initSentry` (only with `SENTRY_DSN` set and `SENTRY_ENABLED`
  not `false`), `sentryEnvironment` (port of `lib/sentry-utils.ts`, same
  vectors), `var release` for `-ldflags "-X main.release=<sha>"`, and
  `reportPanics`. `httpx.Recover` has no hook, so `reportPanics` is a
  separate middleware placed inside it: it reports the panic (request
  stripped of body, query, cookies, Authorization) and re-panics for
  `httpx.Recover` to answer. Not reported to Sentry: 5xx responses that are
  not panics. No traces are sent.
- E56 needs no exemption: the session middleware never refuses a request
  without a session. `server_test.go` checks it with no cookie.
- MCP is still to be registered: `mcp.Register(mux, d.Config, d.Ops, d.Auth)`.

## Type generator (`cmd/gentypes`)

`go run ./cmd/gentypes [-o file | -check file]` from `api/`. Reads
`ops.WireTypes()`, and the ops source for doc comments. Rules are on
`render` in `gen.go`. Since 2026-11-28 its output IS
`web/src/api/types.gen.ts`: regenerate with `make types` from the
repository root; `make types-check` (or `npm run types:check` in `web/`)
fails with a diff when the file is stale. How the differences in
`types-diff.md` were settled, and the checks that keep the wire, the tags
and the TypeScript together, are in `types.md`.

## Deviations from the old behaviour (for DECISIONS.md)

1. **A required body member that is missing is 400 "Invalid request body"**
   (old: reached the database as NULL/undefined → that endpoint's
   DATABASE_ERROR, e.g. "Failed to add member" for a missing `role`).
2. **`null` for a member whose type does not include null is 400 "Invalid
   request body"** (old: NULL reached the database → DATABASE_ERROR; e.g.
   `{"name": null}` on E4/E5). Calling `ops` directly with `ops.Null` still
   reaches the database and gets the old DATABASE_ERROR.
3. **A path id outside the int4 range is 400 "Invalid request parameters"**
   (old: Postgres "out of range" → DATABASE_ERROR).
4. **The member-added notification reads the preference after the commit**
   (in `notify`, already recorded there): a failed preference read no longer
   fails the add.
5. The old "explicit `undefined` date means unchanged" (updateCompetition)
   cannot be expressed in JSON; absent means unchanged.
6. Operation log lines: one error line per failure with `operation` and the
   cause; the old debug/info lines with durations are not reproduced (the
   request log has the duration).

## Quirks reproduced on purpose

S1–S7 (all seven SURPRISE tests of this area, same names); non-admin gets
UNAUTHORIZED not NOT_FOUND for a missing or public competition on update;
empty PATCH body (or only `is_private`) → DATABASE_ERROR "Failed to update
competition"; date validation skipped when any of the three is null, so the
CHECK constraints answer; an absent date on create is left out of the INSERT
and `forecasts_open_date` defaults to the epoch; delete is two transactions
and site-admin only; site admin may add members and list eligible ones but
not remove or change roles; the last-admin guard covers self-removal only;
roles are not validated (CHECK → DATABASE_ERROR); roster emails nulled in
application code; counts and rosters are empty, not errors, for callers who
cannot see them; `updated_at` on a role change comes from the application
clock, and `UpdateCompetition` does not touch `updated_at`; a duplicate
competition name (`name_unique`) is the generic DATABASE_ERROR; unordered
lists stay unordered.

## For API.md (the old code and this implementation agree; the contract is silent or loose)

- §1.4: say what a missing required member and a `null` for a non-nullable
  member answer (deviations 1 and 2).
- §1.1 / §1.4: "not a base-10 integer" should add "or outside the int4
  range" (deviation 3).
- E4, E5: the DATABASE_ERROR list should include a duplicate name
  (`competitions.name` is unique).
- No line of API.md §4.1, §4.2 or §4.7 was found to contradict the old code.

---

# Second slice: props, options, forecasts, resolutions (E14–E29)

State (2026-11-28): DONE, store + ops + handlers + tests. From `api/`:
`gofmt -l .` prints nothing, `go build ./...`, `go vet ./...`,
`go test -count=1 ./...` pass with Docker.

## What the next task can reuse (shared files)

- `ops/types_shared.go`: `PropKind` (enum), `IdResponse`, `EnabledResponse`,
  `PropCreated`, and `NullableID` / `ops.ID(n)` / `ops.NullID` for query
  parameters that are "an int or the literal null" (not a wire type).
- `api/query.go` (new, beside `pathID`): `queryInt`, `queryIntRequired`,
  `queryPositiveInt`, `queryBool`, `queryNullableInt(Required)`,
  `queryNullableInts` (repeatable), `queryNullableBools` (repeatable),
  `single`. Wrong type, missing-required, and a single-valued parameter given
  twice are all 400 "Invalid request parameters". `api.go` gained
  `msgUnknownSortKey`.
- Sort allow-lists: the list lives in `store` (`forecastSortColumns`,
  `store.ParseForecastOrder`), `ops.ParseForecastSort(sort, order)` wraps it
  (api cannot import store), and the handler answers `!ok` with
  `msgUnknownSortKey`. E31 should copy this.
- `store/sqlargs.go`: `sqlArgs` (numbered placeholders for statements built
  from optional parts), `IDFilter`, `where`.
- `store/feature_flags.go` `FeatureEnabled(ctx, q, userID, name)`: the old
  `featureEnabled`; E40 needs exactly this.
- `ops.attachOptions` (in `props.go`): the old `lib/attach-options.ts` over
  `rules.AttachOptions`; E47 will want it.
- Request members whose raw names matter: the handler calls
  `httpx.DecodeJSONMembers` and passes the names as `members []string`
  (`UpdateProp`, `UpdateForecast`). `decodeBody` is NOT used there, so a null
  reaches the operation as PATCH's "set NULL".
- `ops.VoidedFlag`: a member decoded by hand that never fails to decode and
  remembers "present but not a boolean". It implements `OptionalType()` so
  `decodeBody` lets null through and the generator writes `?: boolean | null`.
- `ops/optional_test.go` `TestWireTypesAreOrderedBySectionNumber` lists the
  sections in order; add yours.
- Test helpers are per-file with a prefix (`pr…`, `fc…`, `rs…`) because
  `ops_test` is one package; `api_test` gained `newWorld`, `wantFieldsError`,
  `wantNullBody`, `wantNumber`, `vPropMembers`, `vForecastMembers`.

## Deviations from the old behaviour (for DECISIONS.md)

7. **E18, E21, E22 anonymous → UNAUTHORIZED "You've been signed out. Sign in
   again to send this."** (old functions: silent success / DATABASE_ERROR /
   VE "Forecast not found"; no browser could reach them signed out). For E22
   it precedes the "Unauthorized" shape check. Already in API.md §8.
8. **Owner and author come from the session** (API.md §8): E16 `personal`
   replaces `user_id`, `created_by_user_id` is always the caller; E21's
   forecast is always the caller's (a site admin can no longer forecast in
   someone's name); E17 cannot rewrite `user_id` / `created_by_user_id`.
9. **E16 "Category is required" always runs** when category, competition and
   `personal` are all absent (old: strict `=== null`, so an omitted field
   skipped it). API.md §8.
10. **E16 `kind: null` over HTTP is 400 "Invalid request body"** (first
    slice's deviation 2); calling `ops.CreateProp` with `ops.Null[PropKind]()`
    gives the old field error "Unknown proposition type".
11. **E26 `limit` must be a positive integer** (400 otherwise). Old: 0 gave an
    empty list and a negative one a DATABASE_ERROR.
12. **Wrong JSON types and missing required members** (E19 `options`, E21
    `prop_id`/`forecast`, E23 `probabilities`) are 400 "Invalid request body"
    (first slice's deviation 1). NOT applied to E16 `text`: a missing text is
    the old field error.
13. Timestamps a client sends keep their sub-millisecond digits (the old code
    went through a JavaScript `Date`); comparisons against the clock are made
    at millisecond precision, as before.

## Quirks reproduced on purpose

No test in this area is named "SURPRISE" (S1–S11 are all elsewhere).
`ListProps` attaches no options, ever; `GetProp` answers nil for missing or
invisible; a site admin is refused in a private competition they do not
administer ("Only competition admins can create props", the same text for a
public one where the rule is "site admins"; a site admin's BEARER token gets
NOT_FOUND there instead, see "The member view on competitions and members");
a hidden competition is NOT_FOUND; prop dates are validated only when both are given; text stored
untrimmed, options trimmed; `competition_id: 0` skips the competition checks
(the old truthiness test) and dies on the foreign key; the flag is read from
the bare pool before the transaction and its failure is "Failed to create
proposition"; `UpdateProp`/`DeleteProp`/`UpdateForecast` do not check the row
count (silent no-op under RLS); `UpdateProp` with `""` text passes, with no
recognised member is DATABASE_ERROR, has no date validation; `kind` in a
PATCH body is refused whatever its value; options are renamed one UPDATE at a
time so the deferred `(prop_id, text)` constraint lets swaps and rotations
commit; `CreateForecast` skips both checks for an invisible prop and lets the
insert fail; forecast deadline is `<=` on the view's effective close date, at
millisecond precision, for site admins too, and nothing checks the open date
(a resolution now closes forecasting: security fix 2); `UpdateForecast`'s wrong-shape body is UNAUTHORIZED
"Unauthorized" and a missing forecast is VALIDATION_ERROR; a null forecast
value reaches the kind trigger (DATABASE_ERROR); a site admin really updates
anyone's forecast; `ListForecasts`' `resolution` filter is the boolean column
(resolved choice props and voids count as null) and an empty non-nil list
matches nothing; unordered lists stay unordered; `community_average` is over
everyone's forecasts once the prop is closed or settled, null before that
(DECISIONS.md, 87) and null for choice props; reads take any `user_id`;
`ResolveProp` keeps the original resolver and (when `notes` is absent) the old
notes unless the overwrite switches between void and answer; a void counts as
"already has a resolution" (VALIDATION_ERROR); deadlines are not checked when
resolving; `DeleteResolution` refuses with the verb "unresolve".

NO LONGER TRUE (security fixes below): "nothing checks a resolution" on
forecast writes; "a value out of range is stored"; "only E27 reads in the
member view (a bearer site admin can still unresolve what they are not part
of)"; "reads have no view" for E20, E24, E25, E26.

## Security fixes after review (2026-11-28)

Four deliberate departures from the old behaviour, all in `ops` and `store`
(no schema change, no trigger, no lock). For DECISIONS.md.

14. **A yes/no forecast must be a probability** (E21, E22). Not finite, or
    outside [0, 1] → VALIDATION_ERROR "Forecast must be between 0 and 1"
    (`ops.probabilityRefusal`). The old browser form has no message for this
    (it clamps or ignores the keystroke), so the wording is new. Checked
    inside the transaction after the prop's own refusals (deadline, settled,
    kind; for E22 also "Forecast not found") and before the write. E22's
    null value is untouched: still the kind trigger's DATABASE_ERROR. Choice
    forecasts (E23) were already checked by `rules.ValidateChoiceForecast`
    ("Probabilities must be between 0 and 1", NaN and infinities included);
    now pinned by a test. The column still has no CHECK: the owner role, or
    any future writer that skips `ops`, can store anything.
15. **A settled prop takes no forecasts** (E21, E22, E23). A visible prop
    with a `resolution_id` (an answer or a void) → VALIDATION_ERROR "This prop
    has been resolved; forecasts are closed". Checked right after the deadline
    check, so a prop that is closed AND settled still answers with the
    deadline and no refusal for an unsettled prop moved. **Not closed: a
    resolution racing a forecast.** Both transactions can read "unsettled"
    and commit (READ COMMITTED, no lock, no trigger), so a forecast can land
    a moment after the resolution it did not see. Closing that needs a
    trigger on `forecasts`/`forecast_options` or a row lock on the prop.
16. **Bearer callers get the member view on every prop and forecast read**:
    E20, E24, E25, E26 now pass `visibility(caller)` like E14/E15. The filter
    is in SQL before ORDER BY and LIMIT. `store.sqlArgs.memberVisible(rel,
    vis)` is the one implementation, used with `v_props` and with
    `v_forecasts` (whose `prop_user_id`, `competition_id`,
    `competition_is_private` describe the forecast's prop). Sessions pass an
    empty visibility: their SQL is unchanged.
17. **Bearer callers get the member view before every prop-scoped write.**
    A prop outside the view answers exactly what that operation answers for
    an id that is not there:

    | Operation | Outside the member view (= unknown id) |
    |---|---|
    | E17 `UpdateProp` | silent success, nothing changed; an empty SET or a value the database cannot take is still DATABASE_ERROR (the statement is run against `noSuchPropID`, so it fails exactly when an unknown id would) |
    | E18 `DeleteProp` | silent success, nothing deleted |
    | E19 `UpdatePropOptions` | NOT_FOUND "Proposition not found or has no options" |
    | E21 `CreateForecast` | DATABASE_ERROR "Failed to create forecast" (the insert is not attempted; row-level security would have let a site admin's through) |
    | E22 `UpdateForecast` | VALIDATION_ERROR "Forecast not found" |
    | E23 `SaveChoiceForecast` | NOT_FOUND "Proposition not found" |
    | E27 `ResolveProp` | NOT_FOUND "Proposition not found" (already so) |
    | E28 `UnresolveProp` | NOT_FOUND "Proposition not found" |
    | E29 `DeleteResolution` | NOT_FOUND "Resolution not found" |

    `ops.propInView` (in `props.go`) is the check for the writes that had no
    prop read of their own; in the rls view it asks nothing.

Tests: `forecasts_test.go` `TestForecastValuesMustBeProbabilities`,
`TestBearerSiteAdminIsHeldToTheMemberView` (reads, LIMIT, every write against
a missing id, a snapshot of the tables, the session control),
`TestForecastDeadlineBoundaries` (settled props); `resolutions_matrix_test.go`
bearer cells; `api/bearer_props_test.go` (handlers and the real gate).

The competition and member operations, `UpdateProp`'s destination and the
stale `ops/views.go` comment, listed here as "still open" when this fix was
written, are done: next section.

## The member view on competitions and members (2026-11-28)

Completes decision 15 for E2, E3 and E5–E13, and for the competition ids
that E16 and E17 take in their BODY. `ops` and `store` only; no schema
change. Sessions are untouched: `visibility(caller)` is empty for them and
`competitionInView` then asks nothing.

**The technique.** `ops.competitionInView(ctx, tx, caller, id)` (in
`views.go`) is called inside the operation's transaction before anything
else. In the member view it asks `store.CompetitionInView` (public, or the
caller has a membership row; `sqlArgs.competitionVisible`, which
`ListCompetitions` now shares) and returns the id unchanged, or
`noSuchCompetitionID` (-1, an id no competition has) when the competition is
hidden or absent. The operation then runs UNCHANGED against that id. So a
hidden competition answers what an unknown id answers by construction, in
every branch and for every edge input, the way `noSuchPropID` does for
`UpdateProp`: the same statements run, find nothing, and fail exactly where
they would for an id that is not there. Nothing was decided per branch.

The view differs from row-level security only for a site admin, so the
"hidden" column below is what a site admin's bearer token gets for a private
competition the admin is not a member of. (For anyone else the competition
was already hidden by row-level security, with the same answer.)

| Operation | Hidden by the member view (= unknown id) |
|---|---|
| E1 `ListCompetitions` | not in the list (already so) |
| E2 `ListWritableCompetitions` | not in the list. Now passes the view; the rule itself already left it out (writing to a private competition takes a membership) |
| E3 `GetCompetition` | NOT_FOUND "Competition not found" |
| E4 `CreateCompetition` | no view: creating is not scoped to an existing competition. A bearer site admin may create public and private competitions, as a session may; of a private one they become the admin member, so it is in their view at once |
| E5 `UpdateCompetition` | site admin: NOT_FOUND "Competition not found"; DATABASE_ERROR "Failed to update competition" for a body with nothing to set (as an unknown id). Non-admin: UNAUTHORIZED "Only admins can update competitions" (as before). No row changes |
| E6 `DeleteCompetition` | NOT_FOUND "Competition not found", whether or not it has props (the prop count is not revealed). Checked in each of the two transactions |
| E7 `ListCompetitionMembers` | `[]` |
| E8 `GetCurrentUserRole` | `null`. Applied for uniformity; it cannot change the answer (hidden means no membership) |
| E9 `GetMemberCount` | 0 |
| E10 `ListEligibleMembers` | site admin: EVERY active user, the hidden competition's own members included, because that is what an unknown id gives a site admin (nobody is a member of nothing). Leaving its members out would name them. Non-admin: UNAUTHORIZED, as before |
| E11 `AddCompetitionMember` | site admin: NOT_FOUND "No active user found with that ID" for an unknown user, otherwise DATABASE_ERROR "Failed to add member" (the foreign key, on the id no competition has); never "User is already a member". No row is written, no notification. Non-admin: UNAUTHORIZED, as before |
| E12 `RemoveCompetitionMember` | UNAUTHORIZED "Only competition admins can remove members" (already so: it takes the caller's own admin membership, which a hidden competition cannot have) |
| E13 `UpdateMemberRole` | UNAUTHORIZED "Only competition admins can update roles" (already so, same reason) |
| E16 `CreateProp`, body `competition_id` | NOT_FOUND "Competition not found". CHANGED: a bearer site admin used to get UNAUTHORIZED "Only competition admins can create props" for a private competition they are not in, which told hidden from missing |
| E17 `UpdateProp`, body `competition_id` (non-null) | the destination is replaced by the id no competition has, so: DATABASE_ERROR "Failed to update proposition" (foreign key) when the statement reaches a row; the usual silent success when it reaches none (prop unknown, hidden, or not the caller's to edit). The prop is not moved and no other member of the body is applied. `competition_id: null` (out of every competition) is not a destination and is not checked |

**Site-admin powers for a bearer caller.** Kept over what the member view
shows: any public competition (E5, E6, E16, and the prop writes), and
private ones the admin belongs to (E6 deletes, E10/E11 list and add, E7
shows addresses, without needing the admin role there). Kept where there is
no competition dimension: E4. Lost, on purpose (DECISIONS.md 15):
everything in a private competition the admin is not a member of. Sessions
keep it all.

**Other ids taken in a BODY, checked:** E21 `ForecastCreate.prop_id` is read
with the view (security fix 17). E11 `MemberAdd.user_id` and the user ids in
query strings are users, which have no view. E19, E22, E23, E27 take option
ids and values that are checked against the path's prop, itself in the view.
`GetCompetitionScores` / `GetUserScoreBreakdown` (another task's
`ops/scores.go`) already pass `visibility(caller)`. Nothing else in E1–E30
takes a competition or prop id.

**Store.** New `store.CompetitionInView(ctx, q, vis, id)`, and
`sqlArgs.competitionVisible` (in `sqlargs.go`). No existing store signature
changed (`GetCompetition` and `MemberRole` are also used by
`ops/resolutions.go`).

Tests: `ops/competitions_test.go`
`TestBearerSiteAdminIsHeldToTheMemberViewOfCompetitions` (a site admin
outside private P and inside private Q: every read and write on P against
the same call on a missing id, an owner-pool snapshot of `competitions`,
`competition_members` and `props` around the writes, Q and a public
competition still working, `CreateCompetition`, a member's own token, and
the session control); `api/bearer_test.go`
`TestBearerMemberViewOfCompetitionsThroughTheRealGate` (E3, E5–E13 through
the real gate, P byte-for-byte equal to a missing id).

Assertions CHANGED ON PURPOSE (both marked in the code):
`ops/competitions_test.go` TestGetCompetitionById "has no view: a bearer
site admin still reads a private competition they are not in" (now
NOT_FOUND; the session half added) and `api/bearer_test.go`
TestBearerScopeBackstop "E3 has no view: the same bearer caller reads it by
id" (now 404; the session half added).

API.md is updated for this and for security fixes 14–17: §1.1, §1.4, §1.5,
§3.4 `PropCreate.text`, §3.5, §4.5's preamble and E2–E29.

Not done, same class, outside this task's files: API.md's entries for E46
and E47 do not carry a **View** line although the code applies the view
(§1.5 says so); API.md §8 does not list the probability rule, the
settled-prop rule or the member view as deliberate differences; the caller
matrix (`matrix_test.go`) has no bearer column for competitions and members.

## For API.md / the inventories (the old code and this implementation agree)

(Every API.md item below, and the three under "For API.md" in the first
slice, has been applied to API.md. The inventories are unchanged.)

- **E21 / §3.5 `ForecastCreate.forecast` / operations.md §2.5**: "out of
  range ⇒ DATABASE_ERROR" is wrong. `forecasts.forecast` is a bare `numeric`
  with no CHECK: the old code stored 1.5, −0.25 and NaN. Only
  `forecast_options` has the 0..1 CHECK. The rewrite now refuses them as a
  VALIDATION_ERROR (security fix 14); API.md should say so.
- **E16 "A proposition with this text already exists" / operations.md §2.3,
  §6.4 item 44**: unreachable with the current schema; `props.text` has no
  unique constraint, so two props with the same text are both created. The
  mapping (any unique violation) is kept.
- **E19 "Options must be unique" at commit**: unreachable through the
  operation (validation already refuses duplicate trimmed labels and every
  option is renamed in the one call); kept, matched on the constraint name.
- **§3.4 `PropCreate.text`** says *req*; E16 says a missing text is the field
  error. E16 (the old code) wins: the Go member is `omitempty`.
- **E22**: add `{"forecast": null}` → 500 "Failed to update forecast".
- **§1.4**: say a non-repeatable query parameter given twice is 400 "Invalid
  request parameters".
- **E18 / operations.md §2.3 deleteProp**: `forecasts` and `resolutions` do
  not cascade from `props` (`prop_options` does), so a prop with a forecast or
  a resolution cannot be deleted: DATABASE_ERROR "Failed to delete prop".
- **operations.md §4.2 / §4.3 "n/a" and "—" cells** have real answers, pinned
  in the three matrix tests (e.g. a member of some private competition adding
  to a public one: U(10); someone else's forecast on a private prop: S gets VE
  "Forecast not found", M/CA a no-op, SA updates).

---

# Third slice: scores, flags, preferences, suggestions, users, stats, mail (E31–E50) and the session mirrors

State (2026-11-28): DONE (see the state line under the table). Work order
was scores → flags and preferences → suggested props → users and stats →
mail → session mirrors.

## Status table

| # | Endpoint | `ops.Service` method | `store` functions | Tests (ops / api) | Status |
|---|---|---|---|---|---|
| E46 | GET …/scores | `GetCompetitionScores(ctx, caller, competitionID, excludeIncomplete)` | `OverallScores`, `CategoryScores`, `CountUnvoidedProps`, `UnvoidedForecastCounts` (`scores.go`, member view via `competitionInMemberView`) | `scores_test.go` TestGetCompetitionScores, TestCompetitionScoresKeepTheOldQuerysRowOrder, TestScoresInPrivateCompetitionsAndBothViews, TestCallerMatrixScores / `TestE46…`, `TestBearerScores` | done |
| E47 | GET …/scores/users/{user_id} | `GetUserScoreBreakdown` | `OverallScores`, `CategoryScores`, `ListScoredForecasts` + `attachOptions` | TestGetUserScoreBreakdown, matrix / `TestE47…`, `TestBearerScores` | done |
| E40 | GET /me/feature-flags/{name} | `FeatureEnabled(ctx, caller, name)` | `FeatureEnabled` (bare pool) | `feature_flags_test.go` TestFeatureEnabled (evaluation table) / `TestE40…` | done |
| E41 | GET /feature-flags | `ListFeatureFlags` | `ListFeatureFlags` (`v_feature_flags.go`, bare pool) | TestFeatureFlagAdministration / `TestE41ToE43…` | done |
| E42 | POST /feature-flags | `CreateFeatureFlag` (returns the id) | `InsertFeatureFlag` | same | done |
| E43 | PATCH /feature-flags/{id} | `UpdateFeatureFlag` | `SetFeatureFlagEnabled` (count ignored) | same | done |
| E44 | GET /me/notification-preferences | `GetNotificationPreferences` | none: `notify.Preferences.Effective` | `notification_preferences_test.go` / `TestE44…` | done |
| E45 | PUT /me/notification-preferences/{type} | `SetNotificationPreference(ctx, caller, type string, in)` | none: `notify.Preferences.Set` | same / `TestE45…` | done |
| E36 | GET /suggested-props | `ListSuggestedProps` | `ListSuggestedProps` (`v_suggested_props.go`) | `suggested_props_test.go` TestGetSuggestedProps / `TestE36E37…` | done |
| E37 | GET /suggested-props/{id} | `GetSuggestedProp` (nil, nil = null) | `GetSuggestedProp` | TestGetSuggestedPropById / same | done |
| E38 | POST /suggested-props | `CreateSuggestedProp` | `InsertSuggestedProp` (no RETURNING) | TestCreateSuggestedProp (limits table) / `TestE38…` | done |
| E39 | PUT /suggested-props/{id}/status | `SetSuggestedPropStatus` | `SetSuggestedPropStatus` (count ignored) | TestSetSuggestedPropStatus / `TestE39…` | done |
| E31 | GET /users | `ListUsers(ctx, caller, UserSort)`; `ParseUserSort` | `ListUsers`, `ParseUserOrder` (`v_users.go`, bare pool) | `users_test.go` TestGetUsers / `TestE31…` | done |
| E32 | GET /users/{id} | `GetUser` (nil, nil = null) | `GetUser` (bare pool) | TestGetUserById / `TestE32…` | done |
| E33 | PUT /users/{id}/active | `SetUserActive` (nil for an unknown id, S8) | `SetUserDeactivatedAt` (count ignored), `GetUser` | TestSetUserActive / `TestE33…` | done |
| E57 | PUT /users/{id}/test | `SetUserIsTest` (NOT_FOUND for an unknown id) | `SetUserIsTest`, `GetUser` | TestSetUserIsTest / `TestE57…` | done |
| E34 | PATCH /users/{id} | `UpdateUser(ctx, caller, id, in UserUpdate, members []string)` | `UpdateUserProfile` (`ErrNoColumns` for `{}`, S10; email always passed unset) | TestUpdateUser (S9, S10; email refused) / `TestE34…` | done (email refused since deviation 27) |
| E35 | GET /stats | `GetAdminStats` | `LoadAdminStats` (`admin_stats.go`, the twelve old queries) | `admin_stats_test.go` TestLoadAdminStats, TestAdminStatsEveryFigure (hand-computed), TestGetAdminStatsRefusals / `TestE35…` | done |
| E48 | GET /announcements/audience-size | `AnnouncementAudienceSize` | none: `Notifier.AnnouncementAudienceSize` (notify's PGStore, as the admin) | `mail_test.go` TestGetAnnouncementAudienceSize / `TestE48…` | done |
| E49 | POST /announcements | `SendAnnouncement` | none: `rules.ValidateAnnouncement`, `Notifier.Announce` | TestSendAnnouncement (real notifier + `notify.Recording`; validation table; error mapping on the fake) / `TestE49…` | done |
| E50 | POST /users/{id}/email | `SendManualEmail` | `GetUser` (bare pool), then `Notifier.ManualEmail` | TestSendManualEmail / `TestE50…` | done |
| E51 E52 E55 E56 | session and shell (served by `auth` / `notify`) | none (mirrors only) | none | `api/session_types_test.go` TestSessionTypeMirrorsMatchTheRealHandlers (real handlers through httptest), TestEveryContractTypeIsRegistered (all 74) | done: `Me`, `ImpersonationStart`, `AppConfig`, `UnsubscribePreview` mirrored in `ops/types_session.go` |
| — | caller matrix §4.4 | — | — | `ops/matrix_other_test.go` TestCallerMatrixEverythingElse (A / U / SA / impersonating SA, every operation) | done |

State (2026-11-28): DONE, store + ops + handlers + tests for E31–E50, and
the four session mirrors. From `api/`: `gofmt -l .` prints nothing,
`go build ./...`, `go vet ./...` and `go test -count=1 ./...` pass with
Docker (every package, including the other tasks' `mcp` and the security
fixes, at the time of the last run).

## What this slice added to shared files

- `ops/service.go`: `Options.Prefs *notify.Preferences` and the field on
  `Service` (E44, E45). `cmd/haruspex/routes.go` `Deps.fill` passes
  `d.Notifier.Prefs`; `opstest.NewWithNotifier` builds
  `notify.NewPreferences(notify.NewPGStore(d.App))` whatever the notifier.
- `ops/types_shared.go`: the three remaining §3.1 enums,
  `SuggestedPropStatus`, `OptionalNotificationType` (values from notify's
  registry) and `SeasonState` (values from `rules`), registered between
  `CompetitionRole` and `ErrorBody` as in API.md.
- `ops/optional_test.go`: the section list runs to 3.14.
- `api/api.go`: `registerFeatureFlags`, `registerNotificationPreferences`,
  `registerSuggestedProps`, `registerUsers`, `registerMail` (and the
  earlier worker's `registerScores`).
- `testdb/factories_dates.go` (new): `Backdate(t, table, id, createdAt,
  updatedAt)` (triggers off, so `updated_at` sticks; tables from an
  allow-list) and `AddActiveDay(t, userID, "YYYY-MM-DD")`.
- `store/feature_flags.go` and `store/users.go` gained functions (below);
  new store files: `v_feature_flags.go`, `v_suggested_props.go`,
  `suggested_props.go`, `v_users.go`, `admin_stats.go`. `store/scores.go`
  now builds its member-view condition on `sqlArgs.competitionVisible`
  (added to `sqlargs.go` by the security task) instead of its own copy of
  the rule.

## Exported API added (ops)

```go
// E46, E47 (earlier worker; unchanged)
func (s *Service) GetCompetitionScores(ctx, caller *Caller, competitionID int64, excludeIncomplete bool) (*CompetitionScore, error)
func (s *Service) GetUserScoreBreakdown(ctx, caller *Caller, competitionID, userID int64) (*UserScoreBreakdown, error)
// E40–E43
func (s *Service) FeatureEnabled(ctx, caller *Caller, name string) (bool, error)
func (s *Service) ListFeatureFlags(ctx, caller *Caller) ([]VFeatureFlag, error)
func (s *Service) CreateFeatureFlag(ctx, caller *Caller, in FeatureFlagCreate) (int64, error)
func (s *Service) UpdateFeatureFlag(ctx, caller *Caller, id int64, in FeatureFlagUpdate) error
// E44, E45
func (s *Service) GetNotificationPreferences(ctx, caller *Caller) (*NotificationPreferences, error)
func (s *Service) SetNotificationPreference(ctx, caller *Caller, notificationType string, in NotificationPreferenceUpdate) error
// E36–E39
func (s *Service) ListSuggestedProps(ctx, caller *Caller) ([]VSuggestedProp, error)
func (s *Service) GetSuggestedProp(ctx, caller *Caller, id int64) (*VSuggestedProp, error)   // nil, nil = null
func (s *Service) CreateSuggestedProp(ctx, caller *Caller, in SuggestedPropCreate) error
func (s *Service) SetSuggestedPropStatus(ctx, caller *Caller, id int64, in SuggestedPropStatusUpdate) error
// E31–E35
func ParseUserSort(sort, order string) (UserSort, bool)
func (s *Service) ListUsers(ctx, caller *Caller, sort UserSort) ([]VUser, error)
func (s *Service) GetUser(ctx, caller *Caller, id int64) (*VUser, error)                      // nil, nil = null
func (s *Service) SetUserActive(ctx, caller *Caller, id int64, in UserActiveUpdate) (*VUser, error)
func (s *Service) UpdateUser(ctx, caller *Caller, id int64, in UserUpdate, members []string) error
func (s *Service) GetAdminStats(ctx, caller *Caller) (*AdminStats, error)
// E48–E50
func (s *Service) AnnouncementAudienceSize(ctx, caller *Caller) (int64, error)
func (s *Service) SendAnnouncement(ctx, caller *Caller, in AnnouncementSend) (*AnnouncementResult, error)
func (s *Service) SendManualEmail(ctx, caller *Caller, userID int64, in ManualEmailSend) (*ManualEmailResult, error)
```

Wire types: `types_feature_flags.go`, `types_notification_preferences.go`,
`types_suggested_props.go`, `types_users.go` (VUser, the two request types,
AdminStats and its nine parts), `types_mail.go`, `types_session.go`, plus
the earlier `types_scores.go`. Every one of the 74 contract types is now
registered (`TestEveryContractTypeIsRegistered`).

Store: `InsertFeatureFlag`, `SetFeatureFlagEnabled`, `ListFeatureFlags`;
`ListSuggestedProps`, `GetSuggestedProp`, `InsertSuggestedProp` (no
RETURNING), `SetSuggestedPropStatus`; `ListUsers`, `GetUser`,
`ParseUserOrder`, `SetUserDeactivatedAt`, `UpdateUserProfile`;
`LoadAdminStats` (+ its row types).

## Deviations from the old behaviour (for DECISIONS.md)

18. **E46, E47 read in the member view for bearer callers** (the security
    requirement): a site admin's token sees a private competition's scores
    only as a member; otherwise E46 is 200 with three empty arrays and E47
    404 "User not found or has no scores for this competition", exactly as
    for an id that does not exist. Sessions unchanged.
19. **E33: an admin who deactivates themself gets their row back.** In the
    old app the read-back went through `getUserById`, which read the session
    again; the now-deactivated admin had none, so the answer was UNAUTHORIZED
    "Only admins can view user details" after the write had committed. The
    old test mocked the session and asserted success, and the inventory and
    API.md say success; here the caller is resolved once per request.
20. **Missing required members are 400 "Invalid request body"** (the first
    slice's deviation 1), with consequences worth naming because the old
    answer was not an error: E49 without `test` was a send to EVERYONE
    (undefined is falsy); E33 without `active` DEACTIVATED the user; E39
    without `status` re-stamped the decider of a decided suggestion (Kysely
    dropped the undefined status) or failed the CHECK on a pending one; E42
    without `enabled` inserted a disabled row. E38 without `prop`, E45 without
    `enabled`, E50 without `subject`/`body` were DATABASE_ERROR/UNKNOWN_ERROR.
21. **`null` for a non-nullable member is 400** (the first slice's deviation
    2): E49 `button_label: null` / `button_link: null` (old: no button), E42
    `name: null` (old: NOT NULL violation, DATABASE_ERROR).
22. **Wrong JSON types are 400** before the operation runs (API.md §8): e.g.
    E34 `{"name": 5}` (old: stored "5"; and the type check now precedes the
    "own profile" check).
23. **E35's clock is truncated to whole milliseconds** (old: a JavaScript
    `Date`), so `as_of` and every boundary match the old ones exactly.
24. E44 reads the stored choices on the bare pool (notify's `UserChoices`)
    where the old code used `withRLS(caller)`; the SELECT policy is
    `USING (true)`, so the rows are the same.
25. E48 counts with `COUNT(*)` (notify's `AnnouncementAudienceSize`) where the
    old code counted the audience query's rows; same number.
26. E49's test-address check is JavaScript's trim (`rules.TrimText`) in ops;
    notify's own check (`TrimJS`) also strips U+0085, which only matters for
    an address made of that one character. Validation uses
    `rules.ValidateAnnouncement` (WHATWG URL parsing: `https:host` resolves to
    `https://host/` as `new URL` did).
27. **E34 no longer changes email** (security fix after review). The old
    `updateUser` let a user set `users.email` to any address, unverified.
    That column is where notification mail goes (comms sends to it) and is
    otherwise set only from identity's verified claims at sign-in, so E34
    now treats `email` exactly as any other member a user may not set: the
    whole update is refused with "You cannot update the following fields:
    email" (same code, same message shape, the same `Object.keys` naming
    order; any other spelling, `Email`, is named as sent). The write takes
    the name alone. Gone with it: "A user with
    this email already exists" (name has no unique constraint, so no unique
    violation is left to report). Nothing user-visible is lost: the old web
    UI never called `updateUser`.
    **Follow-up done (2026-11-29):** `ops.UserUpdate` has no `Email` member
    (and `store.UpdateUserProfile` no email column), `types.gen.ts` is
    regenerated, and `web/src/api/hooks/users.ts` and its test say name only
    and mock the refusal the server sends. An `email` member is still
    refused by name, whatever its JSON type (`{"email":5}` was "Invalid
    request body" while the field existed).

## Quirks reproduced on purpose

S8, S9, S10 (the three SURPRISE tests of this area, same names and
assertions). E32 is admin-only even for one's own row; E34 is self-only even
for a site admin, an impersonating admin edits the target; E34's refused
members are named in JavaScript's `Object.keys` order (array-index names
first, ascending, then document order), each once; `{}` is DATABASE_ERROR;
`""` is stored and a `null` name is DATABASE_ERROR (email is refused before
any write, deviation 27, so the old "A user with this email already exists"
is gone). E33, E39, E43 do not check the row count
(unknown id = success; E33 then answers null). E40: the caller's own row
beats the default row, someone else's never counts, no row is off, any name
is accepted; E41 has no order; E42 accepts any name, and a second row for
`(name, user_id)` (NULLS NOT DISTINCT, so two default rows too) or an unknown
user is DATABASE_ERROR. E36–E39: site admins only, even the author cannot read
a suggestion; trim, UTF-16 lengths, exactly 500 accepted under the "under 500"
wording, blank notes are null, first failure only as message and as the one
field error; no RETURNING; decider and time from the session and the
application clock; reopening clears all three; any transition; accepting
creates no prop; a status outside the enum is the CHECK's DATABASE_ERROR.
E35: ownerless standalone props count as "personal", every private
competition is "taking forecasts", `complete` is not capped (a non-member
site admin's forecasts count), forecasters by week count a forecast's
creation OR last change, a deactivated user's opt-out is not counted,
`last_30_days_still_active` excludes since-deactivated accounts. E49: a test
copy ignores the admin's own preference and carries the unsubscribe link; a
failed publish is counted, not fatal; an empty audience is 0/0; the sender is
in the audience. E50: deactivated users ARE mailed; every failure after
validation (the user read included) is UNKNOWN_ERROR "Failed to send email";
the address is checked with trim but published untrimmed. E44/E45 messages
say "signed in", the others "logged in". Unordered lists stay unordered.

## For API.md / the inventories (old code wins; the line to fix)

- **API.md §1.5** "The view applies to exactly these endpoints: E1, E14,
  E15, and E27": add E46 and E47 (bearer callers: member view; a hidden
  competition answers as a missing one), as well as the security task's
  E20, E24–E26 and prop-scoped writes.
- **API.md E33 / operations.md §2.8 setUserActive "An admin may deactivate
  themselves"**: true of the old test (mocked session), not of the old app,
  which answered UNAUTHORIZED "Only admins can view user details" after the
  write (deviation 19). Owner to confirm the new behaviour.
- **API.md §3.8 `UserUpdate`**: done. It is `{ name?: string }` now
  (deviation 27), and E34's errors list the `null` name's DATABASE_ERROR.
- **API.md §3.13 / E49**: say that `button_label`/`button_link` may not be
  `null` (old: null = no button) and that a missing `test` is the generic 400
  (old: a full send).
- **API.md E39** "`status` … req (must be present)": add that a missing
  status is 400 (old: see deviation 20).
- **database.md §2.1 `users.email` "[baseline uncertain]"**: the schema
  snapshot the tests load has `users_email_key UNIQUE (email)` and NOT NULL,
  so E34's "A user with this email already exists" was reachable there.
  Moot since deviation 27: E34 no longer writes email.
- **operations.md §4.4 hasFeatureEnabled "else U(24)"**: unreachable (E40
  always evaluates the caller; API.md §8).
- **operations.md §3.9 "twelve queries in parallel"**: they shared one
  transaction, so the driver ran them one at a time; here they run in turn,
  same results.
- `ops/views.go`'s comment still lists only E1/E14/E15 as the reads with a
  view (left alone: the security task named it as outside its files too).
