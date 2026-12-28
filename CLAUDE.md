# CLAUDE.md

Guidance for anyone working in this repository: Claude Code, the software
factory's agent, and the owner. The factory agent is told to read this file
first. It can read and edit files but cannot run anything, so every command
below is for a person or for CI.

## The project

Haruspex ([haruspex.fyi](https://haruspex.fyi)) is a forecasting-tournament
site inspired by Philip Tetlock's Good Judgment Project. Readers put a
probability on **props** (statements about the future) inside
**competitions** (time-bound tournaments, public or private), and are scored
by Brier score once a prop resolves. Site admins run users, competitions and
feature flags; a private competition also has its own member admins.

It is two programs shipped as one image and served from one origin:

- **`api/`**, a Go server. It serves the JSON API (`/api/v1/*`), health
  (`/api/health`), the one-click unsubscribe (`POST /api/unsubscribe`),
  sign-in (`/oauth/login`, `/oauth/callback`), the MCP server (`/mcp`,
  `/.well-known/oauth-protected-resource/mcp`), and the built frontend for
  every other path (`index.html` for any path that is not a file).
- **`web/`**, a single-page app: Vite, React 19, TypeScript, React Router,
  TanStack Query, Tailwind 4, Radix primitives, React Hook Form and Zod.

These replaced a Next.js app in November 2026. The old app was the
specification: its behaviour was ported quirks included, and every deliberate
departure is numbered in `docs/rewrite/DECISIONS.md`. The HTTP contract
between the two halves is `docs/rewrite/API.md`.

## Layout

| Path | What |
|---|---|
| `api/` | The Go module (`github.com/eswan18/haruspex/api`); Go as pinned in `api/go.mod` |
| `web/` | The frontend; its own `package.json` |
| `db/` | `migrations/` (the schema history), `runner/` (the Node migration runner and its manifest), `scripts/` (build the runner, regenerate manifests and the Go test schema), `testing/` (the test database the scripts and the smoke suite build), `types.ts` (Kysely types for that tooling), `sql_scripts/` (SQL run by hand) |
| `e2e/` | The Playwright smoke suite, run against the real server |
| `k8s/` | Kustomize base and the staging and prod overlays, the ArgoCD applications, `manifests.test.ts` |
| `tests/guard/` | Tests of the factory's rules in `.github/guard/` |
| `.github/` | CI (`pr-checks.yml`), the factory's workflows and rules, Dependabot |
| `docs/` | Design documents (see the README) |
| root | `package.json` (the tools package: migrations, smoke suite, lint and tests of the rules), `Makefile`, `Dockerfile`, `cloudbuild.yaml`, `cloudbuild-preview.yaml`, `playwright.config.ts`, `vitest.config.ts`, `.config/kysely.config.ts` |

### Go packages (`api/`)

| Package | Job |
|---|---|
| `cmd/haruspex` | `main`: config, Sentry, the database pool, the startup schema and role checks, listen. `routes.go` wires every package (one line each); `server.go` holds the middleware order and the non-page content security policy |
| `cmd/gentypes` | Writes `web/src/api/types.gen.ts` from the registered Go wire types |
| `cmd/genmanifest` | Writes `internal/schema/manifest_gen.go` from `db/migrations/` (run by `go generate`) |
| `internal/config` | Every environment variable, read and validated once at start |
| `internal/db` | The pool, `WithRLS`, `WithoutUser`, classification of database errors, and the startup role check (`CheckRole`) |
| `internal/schema` | The startup check: the database's migrations must equal the build's |
| `internal/auth` | Sessions, token validation, refresh, impersonation, the OAuth routes, the bearer gate, and `/api/v1/me`, `/impersonation`, `/logout`, `/config` |
| `internal/httpx` | JSON in and out, the error envelope, the cross-site check, request id, logging, panic recovery |
| `internal/rules` | Pure functions, no I/O: prop status and kinds, forecast validation, scoring, leaderboard, calibration, competition status, prop write access, safe return paths |
| `internal/store` | SQL, one file per table or view; plain `pgx`, parameterised; sort keys from an allow-list |
| `internal/ops` | The operations: one method per operation, the caller, `ops.Error`, the wire types. Everything else is a thin caller of it |
| `internal/api` | HTTP handlers: decode, call one `ops` method, encode |
| `internal/mcp` | The MCP server and its seven tools, calling `ops` |
| `internal/notify` | Pub/Sub publishing, the notification registry, preferences, unsubscribe tokens and their two endpoints |
| `internal/web` | Serves the built frontend and the page's content security policy |
| `internal/testdb` | Test only: Postgres in Docker, the schema snapshot `schema.sql`, the non-owner role, factories |

Import rules: `rules` imports nothing from this module; `store` imports `db`
only; `ops` may import `rules`, `store`, `db`, `notify`; `api` and `mcp`
import `ops`; nothing imports `api`; `notify` must not import `ops` or
`httpx`. Errors are wrapped with context and never discarded; no panics
outside `main`; `context.Context` comes first in anything that does I/O;
logging is `log/slog`, and never logs tokens, cookies, secrets or email bodies.

### Frontend areas (`web/src/`)

| Path | What |
|---|---|
| `api/` | The only way to reach the server: `client.ts` (fetch wrapper; throws `ApiError`), `errors.ts`, `dates.ts` (where timestamps become `Date`s), `keys.ts` (every query key), `query-client.ts` (defaults, `resetSession`), `types.gen.ts` (generated), `hooks/` (one file per resource) |
| `mocks/` | The MSW stand-in server: one handler file per domain, `builders.ts`, `fixtures.ts`, `http.ts` (`apiPath`, `apiError`, `noContent`, `failEndpoint`), `handlers.ts` (`defaultHandlers`), `server.ts` |
| `routes/` | `route-table.tsx` (every page as data, with its access level: `public`, `signed-in` or `admin`), `router.tsx`, `guard.tsx`, the root layout, loading sheets, error boundaries |
| `pages/` | One file per route, default export, mirroring the old app's page tree |
| `components/` | `ui/` (the Radix-based primitives) and the feature components and sheets |
| `hooks/` | `useServerAction`, `useToast`, `useCurrentUser`, `useFeatureFlag`, `useLogout`, `getBrowserTimezone` |
| `lib/` | Pure logic carried over from the old app (prop status, kinds, leaderboard, calibration, time formatting, email markdown, announcement checks, the notification registry), Sentry, stale-bundle recovery, and `navigation.ts` (a stand-in for the old `next/navigation`) |
| `test/` | `setup.ts` (fails a test on any request no handler answers), `render.tsx` (`renderApp`, `renderWithProviders`) |
| `globals.css`, `fonts.css`, `main.tsx`, `app.tsx` | Styles, fonts, entry point, providers |

## Commands

### Go server (from `api/`)

```bash
gofmt -l .                     # must print nothing; CI fails otherwise
go vet ./...
go test ./...                  # CI runs go test -count=1 ./...
go run ./cmd/haruspex          # the server; needs the environment below
go generate ./internal/schema  # after adding a migration
```

Database tests start `postgres:16-alpine` in Docker through Testcontainers,
load `internal/testdb/schema.sql` and run as the non-owner role, so
row-level security is really in force. Without Docker they skip with a
message.

### Frontend (from `web/`)

```bash
npm ci
npm run dev          # Vite dev server; proxies the API to :3000
npm run typecheck
npm run lint
npm test             # Vitest + Testing Library, against the MSW mocks
npm run test:watch
npm run build        # typecheck, then vite build into web/dist
npm run types:check  # same as make types-check; needs Go
```

### Generated types (from the repository root)

```bash
make types         # regenerate web/src/api/types.gen.ts
make types-check   # fail with a diff when it is stale (CI)
```

### Tools package (from the repository root)

```bash
npm ci
npm run lint            # ESLint over db/, e2e/, k8s/, tests/guard/, .github/guard/ (not web/, api/)
npm run typecheck
npm run test:guard      # Vitest: tests/guard, k8s/manifests.test.ts, db/**/*.test.ts; no Docker
npm run build:migrate   # writes dist/migrate/index.js; fails if db/runner/manifest.ts is stale
npm run test:e2e        # the smoke suite
```

### Smoke suite

```bash
npx playwright install chromium                            # once
npm run test:e2e                                           # from the repository root
E2E_APP_PORT=3200 E2E_IDP_PORT=3201 npx playwright test    # if 3100/3101 are busy
npx playwright test e2e/mock-truth.e2e.ts                  # one spec (global setup still runs)
```

It needs Docker, Go and `web/node_modules`. Global setup builds the frontend
and the Go binary, starts Postgres (built by `db/testing/`), a stub identity
provider (`e2e/support/idp-stub.ts`) and the server, seeds data
(`e2e/support/seed.ts`), and signs each session user in through the real
OAuth flow; there is no app-side auth bypass. `E2E_WEB_BUILD`
(`auto`/`always`/`never`) and `E2E_SERVER_BINARY` skip or force the builds.
`MOCK_TRUTH_NOTES=1` prints the mock-truth notes. The fixture
(`e2e/support/fixtures.ts`) fails a test on any page error, any 5xx, any
request to another host, and any `/api/v1` 4xx the spec did not declare with
`apiErrors.allow`. Add browser checks only for flows that cross layers; detail
belongs in the Go and Vitest suites. `e2e/routes.e2e.ts` reads
`web/src/routes/route-table.tsx` and fails when a route is not in its `SWEEP`,
`COVERED` or `SKIPPED` lists.

### Running it locally

1. **Postgres.** `local-pg-container.yaml` copies prod into a local Postgres
   17 on `127.0.0.1:2345` (database `forecasting`, owner `admin` /
   `admin_pw`), creates `app_user` (password `app_user_pw`) and gives it the
   grants the migrations give it. It needs
   `ADMIN_DATABASE_URL`, a connection string that can `pg_dump` prod, in
   `.env.prod`:

   ```bash
   docker compose --env-file .env.prod -f local-pg-container.yaml up
   ```

2. **Migrate it** if `db/migrations/` has anything prod has not run yet (as
   the owner; `npm ci` at the root first):

   ```bash
   DATABASE_URL='postgresql://admin:admin_pw@localhost:2345/forecasting' npm exec kysely migrate up
   ```

3. **The server**, connected as `app_user`. There is no `.env` loading:
   export the variables.

   ```bash
   cd api
   export DATABASE_URL='postgresql://app_user:app_user_pw@localhost:2345/forecasting'
   export IDP_BASE_URL='...' IDP_PUBLIC_URL='...' IDP_AUDIENCE='ethanswan:haruspex'
   go run ./cmd/haruspex
   ```

4. **The frontend**, in a second terminal: `cd web && npm run dev`, then open
   the URL Vite prints. Vite serves the page and proxies `/api`, `/oauth`,
   `/mcp` and `/.well-known` to `http://localhost:3000`
   (`HARUSPEX_API_TARGET` points it elsewhere), so the browser sees one
   origin. To use one process instead, `npm run build` in `web/` and start
   the server with `WEB_DIST=../web/dist`, then open `http://localhost:3000`.

Signing in also needs `IDP_CLIENT_ID`, `IDP_CLIENT_SECRET` and
`APP_BASE_URL` (the origin the browser uses: Vite's when going through it),
and identity must have `${APP_BASE_URL}/oauth/callback` registered for that
client. A connection string whose host is `localhost`, `127.0.0.1` or `::1`
gets no TLS; any other host must present a certificate the system trusts for
its name (`sslmode=verify-full`), unless the string names an `sslmode` itself.
The migration runner and kysely-ctl apply the same rule (`db/runner/ssl.ts`);
see decision 72.

**Environment variables** (`api/internal/config/config.go` is the full list):

| Variable | Notes |
|---|---|
| `DATABASE_URL` | Required. The `app_user` connection; never the owner's |
| `IDP_BASE_URL` | Required. identity for server-to-server calls (token, refresh, userinfo, keys) |
| `IDP_PUBLIC_URL` | Required. identity as browsers see it; also the expected token issuer |
| `IDP_AUDIENCE` | Required. The audience session tokens must carry (`ethanswan:haruspex`) |
| `IDP_CLIENT_ID`, `IDP_CLIENT_SECRET` | Sign-in fails without them; the server still starts |
| `APP_BASE_URL` | This app's public origin: OAuth redirect, mail links, the cross-site check. Required when `NODE_ENV=production` (DECISIONS 80) |
| `JWT_SECRET` | Keys impersonation cookies and unsubscribe links. Required, and at least 32 bytes, when `NODE_ENV=production` |
| `MCP_RESOURCE_URL` | The audience of bearer tokens; without it `/mcp` and bearer requests answer 503 |
| `PUBSUB_TOPIC`, `GCP_PROJECT_ID` | Needed at the first publish, not at start |
| `CSP_IMG_SRC`, `CSP_CONNECT_SRC` | Outside origins for the page's policy; see "Content security policy" |
| `ENV` | Default `local`; names the environment for the banner (`/api/v1/config`) |
| `NODE_ENV` | `production` turns on `Secure` cookies; `development` logs every level |
| `SENTRY_DSN`, `SENTRY_ENABLED`, `SENTRY_TRACES_SAMPLE_RATE` | Server Sentry; empty DSN or `SENTRY_ENABLED=false` turns it off |
| `LOG_LEVEL`, `PORT`, `HOST`, `WEB_DIST` | Defaults `info`, `3000`, every interface, `./web/dist` |

A missing required variable, or a bad `PORT` or CSP origin, stops the server
at start with every problem listed at once.

## Database

PostgreSQL. The application connects as `app_user`; only migrations connect
as the owner. What `app_user` may do is decided by the migrations alone (see
"What app_user may do" below).

- **Tables**: users, forecasts, props, competitions, categories, resolutions,
  feature_flags, competition_members (roles: `admin`/`forecaster`),
  notification_preferences, suggested_props, user_active_days (one row per
  user per UTC day signed in, written by `internal/auth` for the real user of
  each cookie request and read by the admin Stats page), plus the choice-prop
  tables prop_options, forecast_options, resolution_options. kysely records
  applied migrations in `kysely_migration`.
- **Test accounts**: `users.is_test`, set by a site admin from the Users page.
  A label, not a permission: forecast progress, the Stats page and the
  announcement audience leave these accounts out, and nothing else does. A new
  admin report about people should too (DECISIONS.md, 88). Anywhere else that
  prints a forecaster's name follows it with `<TestMark userId={...} />`
  (`web/src/components/test-mark.tsx`), which shows only to site admins; do
  not add the flag to responses other readers get.
- **Prop kinds**: `props.kind` is `binary` (one yes/no probability, the
  header row's `forecast`/`resolution`), `one_of`, or `any_of`; the choice
  kinds leave the header value null and carry a probability or outcome per
  option in the `*_options` child tables.
- **Voided props**: a prop of any kind can be settled as a void
  (`resolutions.voided`): no `resolution`, no option outcomes, scored for
  nobody (`v_forecasts.score` is null). `resolution_id IS NOT NULL` still
  means "settled"; `resolution_voided` (on `v_props`/`v_forecasts`) and the
  `voided` prop status tell a void apart. A CHECK, the kind trigger and a
  deferred constraint trigger keep a value and outcome rows off a void.
- **Views**: prefixed `v_` (`v_forecasts`, `v_props`, `v_prop_options`,
  `v_competition_members`, `v_users`, `v_feature_flags`,
  `v_suggested_props`) for the joined reads. `v_forecasts` computes the
  score.
- **Personal props** belong to one reader: no competition, no scoring, no
  audience. They are gated on the `personal-props` feature flag (the `/props`
  pages and creation). A personal prop's deadline lives on the prop, so prop
  status falls back to it when there is no competition.

### What app_user may do

Exactly what the server's SQL needs, granted by the migrations and nothing
else: `db/migrations/1796860800000_least-privilege-app-user.ts` revoked the
old blanket grants (DML on every table, and default privileges handing every
future table over) and granted table by table, and each later table's own
migration grants for itself. UPDATE is always per column. So `app_user`
cannot write `users.is_admin` or delete a user, cannot write
`kysely_migration` (it may read it, for the startup check) or touch
`kysely_migration_lock`, and cannot move a forecast to another prop or user
(`update_own_forecasts` checks only `user_id`; the grant covers `forecast`
alone). Sequences get `USAGE` only, and only where the server inserts. The
snapshot `api/internal/testdb/schema.sql` shows the result as `GRANT` lines.

- **The role is created by hand, before the migrations run**:
  `db/sql_scripts/create_app_user.sql`, which is only `CREATE ROLE`. A
  migration that grants is guarded on the role existing, so on a database
  where the role came later the grants were skipped; that script says how to
  replay them.
- **Nothing is granted implicitly.** There are no default privileges for
  `app_user`, so a new table is invisible to the server until its migration
  grants it (see "Adding a migration").
- **The tests run under the real grants.** The test databases create
  `app_user` before migrating and grant it nothing themselves
  (`db/testing/globalSetup.ts`), so the Go suite and the smoke suite exercise
  every operation with production's privileges. `testdb_test.go` pins the
  refusals (`TestAppRoleLacksWhatTheServerNeverDoes`) and that nothing is
  implicit (`TestAppRoleHasNothingImplicit`).
- **Nothing the server runs can make a site admin.** `users.is_admin` is
  granted for reading only, so the sign-up INSERT must not name it; its
  default is `false`. Make one by hand, as the owner.
- **The local copy** (`local-pg-container.yaml`) restores prod with
  `--no-acl` and replays the snapshot's `GRANT` lines, so it holds no list of
  its own; `db/sql_scripts/app-user-grants.test.ts` keeps that replay
  complete.

### Time limits and the JIT threshold

Every transaction `db.WithRLS` opens sets, in its first statement and
transaction-local (Neon's pooler is PgBouncer in transaction mode and keeps
no session state, so connection-level settings would not hold):

| Setting | Value | Why |
|---|---|---|
| `statement_timeout` | 15 s | hundreds of times what any statement here takes |
| `idle_in_transaction_session_timeout` | 10 s | nothing waits on anything but Postgres inside a transaction |
| `lock_timeout` | 5 s | transactions are short; a longer wait is queued behind something abnormal |
| `jit_above_cost` | 1,000,000 | see below |

`db.DefaultLimits` and `jitAboveCost` in `api/internal/db/db.go` are the
values and their reasoning; tests shorten them with `Pool.WithLimits`. Every
request to `/api/v1` and `/mcp` also has a 30 s context deadline
(`requestTimeout` in `api/cmd/haruspex/server.go`), which is what ends a
query on the bare pool (no transaction, so no `statement_timeout`) and a
wait for one of the pool's ten connections. A timeout is the operation's
ordinary 500 `DATABASE_ERROR` with its usual message; the log line says
"timed out" and names the limit (`db.TimeoutOf`). DECISIONS.md, 74.

**The JIT threshold.** Postgres compiles a query with its JIT when the
planner's cost estimate passes `jit_above_cost` (default 100,000). The
estimate for a sorted read of `v_forecasts` grows with the number of
forecasts, mostly from the choice-prop scoring subquery, which the planner
prices for every row though it seldom runs. It was about 41,000 at 1,467
forecasts, so the default would have been crossed near 3,500, after which a
query that runs in milliseconds would spend a second or so being compiled.
Raised tenfold, JIT is still there for a genuinely huge query.

It used to live only on the role, set by hand (on prod on 2026-11-29;
staging follows, being a copy):

```sql
ALTER ROLE app_user SET jit_above_cost = 1000000;
```

That is now redundant for every transaction, and a rebuilt database or a
new environment no longer needs it for the views to stay fast. Keep it
anyway: it still covers the queries on the bare pool and anyone who
connects as `app_user` by hand, and costs nothing. (A role-level
`statement_timeout` would likewise be the only server-side bound on bare-pool
queries, which the request deadline ends on the client side only; it has not
been set.)

If list pages become slow with nothing in a deploy to explain it,
`EXPLAIN (ANALYZE)` the query and look for a `JIT:` section. The test
databases turn JIT off outright (`api/internal/testdb`,
`db/testing/globalSetup.ts`), because with no statistics every view query
would be compiled; the transaction-local threshold does not turn it back on.

### Row-level security and `db.WithRLS`

Authorization lives in the database. Fourteen tables have row-level
security, with policies that read the transaction-local setting
`app.current_user_id`; `users` is not one of them (nor `categories`,
`feature_flags`, `browser_refresh_claims`, `kysely_migration` or
`kysely_migration_lock`). On those, the grants are the only control (see
"What app_user may do"). `Pool.WithRLS(ctx,
actor, fn)` opens a transaction whose first statement is `SELECT
set_config('app.current_user_id', $1, true)` (plus the time limits and JIT
threshold above, in the same statement) and runs `fn` inside it
(`db.User(id)`, or `db.Nobody` for an anonymous caller). Traps, all silent:

- It works only for a non-owner role. Nothing is `FORCE ROW LEVEL
  SECURITY`, so the owner bypasses every policy (so do a superuser and a
  `BYPASSRLS` role). The server now refuses to start as such a role (see
  "The startup role check"), but code that is handed a pool is not checked:
  tests must use `testdb`'s `App` pool, never `Owner`, except to seed and
  assert.
- A query on the bare pool is **anonymous**, not an error: it sees what a
  signed-out visitor sees. Use the bare pool only for tables with no
  policies (users, categories, feature_flags, kysely_migration).
- A policy that hides a row from UPDATE or DELETE makes the statement affect
  zero rows; only a `WITH CHECK` failure raises. Two constraints are
  deferred, so `WithRLS` can fail at commit after `fn` returned nil.
- **An aggregate or a `NOT EXISTS` over `forecasts` counts only the rows the
  caller can see**, and other people's on an open prop are held back (below),
  so it is quietly wrong, not refused. An average must be null until release
  (`averageReadable` in `store/v_props.go`); a count or "has forecast" for
  someone else goes through a `SECURITY DEFINER` function that checks the
  competition itself (`unvoided_forecast_counts`, `forecasted_prop_ids`).

**Held-back forecasts** (DECISIONS.md, 87). Nobody but a site admin reads
another person's forecast on a prop, or any average, until forecasting on it
closes or it is settled; who has forecast, and how many, is not a secret. The
SELECT policies enforce it through `released_prop_ids()`, which must keep
agreeing with `rules.GetPropStatus`'s "open"
(`TestReleasedPropsAreTheOnesNoLongerOpen`). The frontend only says so, with
`forecastsHeldBack` in `web/src/lib/held-back.ts`: never show a count or an
average built from E20's rows without asking it.

### The startup schema check

The server refuses to start when the database's `kysely_migration` names are
not exactly the build's list, `api/internal/schema/manifest_gen.go`, in
either direction: behind (a migration not yet run) or ahead (an old image on
a newer schema). It prints what differs and exits 1, which keeps a pod out of
rotation. It never applies migrations, and it fails closed everywhere,
including locally. The Node runner (`db/runner/`) checks the same thing after
migrating, against its own copy of the list, `db/runner/manifest.ts`.

### The startup role check

Right after the schema check, `db.CheckRole` (`api/internal/db/role.go`)
refuses to start when the role the pool connects as (`current_user`, not a
fixed name) is exempt from row-level security: a superuser, a `BYPASSRLS`
role, or the owner of a table with row-level security, directly or through
membership it inherits. The pod has two secrets that both arrive as
`DATABASE_URL`, the owner's for the `migrate` initContainer and `app_user`'s
for the app; swapped, every policy would silently be skipped. It lists every
reason at once and exits 1, and treats a failure to ask as a refusal. On
success it logs the role name at info level. It fails closed everywhere;
local development, `testdb`'s `App` pool and the smoke suite all connect as
`app_user`, which passes. Owning a `v_` view is deliberately not a failure:
the views over tables with policies are `security_invoker`, so their owner
does not matter (DECISIONS.md, 77).

### Adding a migration

Migrations are TypeScript files run by kysely (`docs/rewrite/DECISIONS.md`,
6). From the repository root:

```bash
npm exec kysely migrate make <description-with-dashes>   # new file in db/migrations/
make migration-artifacts                                 # regenerates the three files below; needs Docker
```

It writes `db/runner/manifest.ts`, `api/internal/schema/manifest_gen.go` and
`api/internal/testdb/schema.sql`, in that order; the Makefile has the three
commands, for running one alone. Under OrbStack, export `DOCKER_HOST` first
(the target says so if it is missing).

**A new table or view needs an explicit `GRANT` to `app_user` in the
migration that creates it**: only the commands the server uses, UPDATE per
column, and `USAGE` on its sequence if the server inserts. Guard it on the
role existing, as the benchmarks migration does:

```sql
DO $$ BEGIN
  IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'app_user') THEN
    GRANT SELECT, INSERT, DELETE ON new_table TO app_user;
    GRANT UPDATE (some_column) ON new_table TO app_user;
    GRANT USAGE ON SEQUENCE new_table_id_seq TO app_user;
  END IF;
END $$;
```

Nothing is granted by default, so a forgotten grant fails
`TestEveryRelationIsGrantedToAppUser` (`internal/testdb`) once `schema.sql` is
regenerated, and every test that reaches the table as `app_user` fails with
"permission denied". A new UPDATE or a new column the server writes in an
existing table needs its grant in a migration too. Never grant in
`db/testing/`, the snapshot or by hand.

Commit all four. Each output has a check that fails when it is stale:
`db/runner/manifest.test.ts` and `npm run build:migrate` for the Node
manifest; `TestManifestIsCurrent` (`internal/schema`) and the Docker build
for the Go one; `TestCheckPassesAgainstTheSnapshotAsAppUser` for
`schema.sql`. If a test helper or the smoke seed needs a new column, update
`db/types.ts` too. Staging and prod run migrations on deploy (see the
README); never migrate them by hand. Locally: `DATABASE_URL='<owner URL>' npm
exec kysely migrate up`. A migration makes rolling back to an older image
impossible without a down-migration, and kysely runs the batch in one
transaction, so `CREATE INDEX CONCURRENTLY` cannot go in one.

## Operations (`api/internal/ops`)

Every server operation is one method on `ops.Service`, and HTTP handlers and
MCP tools are thin callers of it. `docs/rewrite/notes/operations.md` ("The
pattern") is the full guide; the essentials:

```go
func (s *Service) AddCompetitionMember(ctx context.Context, caller *Caller, competitionID int64, in MemberAdd) (*CompetitionMember, error)
```

- **The caller.** `*ops.Caller` holds the user, the real user when
  impersonating, the view, whether it came by bearer token, and its scopes.
  Nil or zero is anonymous; every method on it is nil-safe (`Anonymous`,
  `UserID`, `IsAdmin`, `Impersonated`, `RealUser`, `EffectiveView`,
  `HasScope`).
- **Errors.** Every refusal is an `*ops.Error{Code, Message, Fields}` made
  with `Unauthorized`, `NotFound`, `Validation`, `ValidationFields`,
  `Database` or `Unknown`. Codes and statuses: `VALIDATION_ERROR` 400,
  `NOT_FOUND` 404, `UNAUTHORIZED` 401 with no caller and 403 with one,
  `DATABASE_ERROR` and `UNKNOWN_ERROR` 500. On the wire:
  `{"error":{"code","message","fields"}}`; success is the bare result, or 204
  where the operation returns nothing. Messages are shown to users verbatim
  and were copied from the old app: never invent or reword one, and never
  pass a driver error's text on.
- **Transactions.** One `s.withRLS(ctx, caller, fn)` per operation. A
  refusal returned from `fn` rolls back. Anything else goes through
  `s.failure(ctx, operation, "Failed to ...", err)`, which logs it and returns
  `Database(message)`. Side effects such as notifications run after the
  commit through `s.after(ctx, name, fn)`.
- **The views.** A session caller (and an anonymous one) has the `rls` view:
  row-level security alone decides. **Every bearer caller, MCP or API, has the
  `member` view**, even a site admin: only public competitions, private ones
  its user is a member of, and its own personal props, on every read and
  before every write; what the view hides answers exactly as a missing id
  does. `ops/views.go` is the one place the view is read. A new operation
  that takes a competition or prop id (in its path or body) must pass
  `visibility(caller)` to its store read, or call `competitionInView` or
  `propInView` first.
- **Where rules go.** A rule anyone can reach goes in `ops`, or in `rules` if
  it is pure, never in a handler, an MCP tool or the frontend, so the site,
  the API and agents cannot disagree. `CreateProp` is the model: it checks the
  `personal-props` flag and `rules.CanCreateProps` for every caller.
- **Types.** Wire types live in `ops/types_<domain>.go`, named as in API.md,
  registered with `registerTypes("<API.md section> ...", ...)`. JSON names
  are snake_case. In requests, `omitempty` means "may be absent" and its
  absence means required; `ops.Optional[T]` only where absent and null
  differ. Responses carry every member (nullable means pointer).
  Timestamps are `time.Time` in UTC and must be named so the client revives
  them: ending `_at` or `_date`, or `as_of` or `start`.
- **Handlers.** `api/<domain>.go`: `route(mux, "METHOD", "/path", h.fn)`,
  `pathID`, `decodeBody`, one `ops` call. `route` re-checks a bearer token's
  scope.
- **Tests.** `ops` tests run on `opstest.New(t)` against real Postgres as
  `app_user`. Each operation has a row in a caller-matrix test
  (`matrix_test.go` and its siblings) with the exact `CODE: message` per kind
  of caller. Old tests were ported under their old names; one named
  "SURPRISE" pins a known quirk on purpose. Change such a test only
  deliberately, together with the behaviour it guards.

## Authentication

- Sign-in is delegated to the **identity** IdP (OAuth 2.0 / OIDC with PKCE);
  this app stores no passwords. `GET /oauth/login?returnUrl=<path>` sends the
  browser to identity; `GET /oauth/callback` exchanges the code, creates or
  syncs the user and sets the cookies. The redirect URI is `APP_BASE_URL +
  "/oauth/callback"`.
- **Cookies**: `token` (identity's access token), `refresh_token`,
  `impersonate`, and short-lived `oauth_*` cookies during sign-in. All are
  HttpOnly, SameSite=Lax, Path=/, and Secure when `NODE_ENV=production`.
  Any replica can validate these cookies. The access cookie stays in the
  browser alongside the refresh cookie so it can identify the old pair after
  idle time. The signed JWT expiry still controls access.
- **Every `/api/v1` request validates the token**: ES256, issuer
  `IDP_PUBLIC_URL`, an expiry and a subject, and an `aud` containing
  `IDP_AUDIENCE`. identity signs every app's tokens with one key, so without
  the audience check any other app's token would work as a haruspex session.
  Change the haruspex client's default resource in identity and you must
  change `IDP_AUDIENCE` with it, or everyone is signed out.
- Near expiry, the web client receives a 428 before the operation runs.
  It sends a separate keepalive POST to `/api/v1/session/renew`, then
  resubmits the operation after a 204. Navigation can cancel the operation
  independently. Web Locks order renewal and logout across tabs where supported.
- Each renewal claims its single-use grant in `browser_refresh_claims` before
  calling Identity. Replicas share the encrypted result for ten seconds with
  requests presenting the same pair. A failed exchange backs off for 30 seconds.
  A valid access JWT continues to work during backoff. An expired JWT during
  an outage gets a 503 so the browser can try again with its existing cookies.
- **A renewal must be earned** (`renewal_guard.go`, DECISIONS.md 81). Only a
  `token` cookie identity signed for this app, expired by at most 30 days,
  may start one; a forged or unreadable one is judged as it stands and never
  renewed. Until 2027-01-15 a `refresh_token` with no `token` cookie still
  renews, from a small shared allowance, for browsers last served before
  #347. Each process also caps exchanges in flight (16), distinct refresh
  tokens per subject (6 per 10 minutes), and remembers a refused refresh
  token for 15 minutes. A request over a limit is treated as a failed
  exchange: backoff, and a 503 only if its token has expired. If identity's
  keys are unreachable the renewal goes ahead, from the shared allowance.
- The browser pins requests to the real and effective account from `/me`.
  A mismatched account receives a 409 before the endpoint can change data.
- **Impersonation**: a site admin starts it with `POST /api/v1/impersonation`
  and stops it with `DELETE`. The `impersonate` cookie is HMAC-signed with
  `JWT_SECRET` and lasts an hour. While it is valid the admin *is* the target
  for every endpoint (the caller, `is_admin = false`, the row-level-security
  identity); only `/api/v1/me`'s `impersonating` flag and the two
  impersonation endpoints look at the real user. The request log names both:
  `userId` is the target and `realUserId` the admin, as bare ids.
- **Bearer tokens**: `/api/v1` also accepts `Authorization: Bearer`,
  validated exactly as `/mcp` validates one (audience `MCP_RESOURCE_URL`,
  scopes `haruspex:read` for GET and `haruspex:write` for anything else; the
  user must exist and be active). Cookies are then ignored, the request gets
  the member view, and it cannot impersonate or sign out.
- **Cross-site rule**: every non-GET `/api/v1` request must send
  `Content-Type: application/json` (even with no body) and, unless it carries
  `Authorization`, a same-origin `Origin` or `Sec-Fetch-Site`; otherwise 403
  "Cross-site request refused".
- Sign-out (`POST /api/v1/logout`) expires `token`, `refresh_token`,
  `impersonate` and `refresh_backoff`. Clearing only `token`, as the old app
  did, was not enough: a request with an unreadable `token` cookie counts as
  near expiry and spends whatever refresh token is left. Sign-out does not
  contact identity, so identity's own session survives and "Continue" on the
  login page can sign straight back in. The weaknesses still kept on purpose
  are listed in DECISIONS.md, 36.

## MCP

`/mcp` is an MCP server (streamable HTTP, stateless) so an agent such as
claude.ai or Claude Code can read and write props as the signed-in reader.
The code is `api/internal/mcp`; its tools call `ops` through the
`mcp.Operations` interface and contain no rules of their own.

- **Seven tools**: `list_competitions`, `list_categories`, `list_props`,
  `get_prop`, `create_prop`, `resolve_prop`, and, for site admins only,
  `list_suggested_props` (registered per request only when the caller is a
  site admin; the operation refuses non-admins as well; it uses
  `haruspex:read`).
- **Two scopes**, issued by identity: `haruspex:read` and `haruspex:write`.
  Every tool checks its own scope where it runs, read tools included.
- **Tools see the member view**, site admins included. An agent acting for an
  admin should not surface what the admin merely could see.
- **The gate** (`auth.Service.AuthenticateBearer`, shared with `/api/v1`)
  fails closed: 401 (no or bad token), 403 (no haruspex scope, unknown or
  deactivated user), 503 (`MCP_RESOURCE_URL` or `IDP_PUBLIC_URL` unset, or
  identity's keys unreachable). A user must have signed in to the site once
  before their token works.
- **Forecasts are read-only to agents.** `get_prop` returns the caller's own
  forecast, and `list_props` takes `forecasted` (true or false) to keep the
  props the caller has or has not forecast, so `status: "open"` with
  `forecasted: false` is "what do I still owe". There is deliberately no tool
  that records a forecast: an agent may not forecast as the reader.
- What an agent sees (tool names, schemas, messages, outputs) matches the old
  server byte for byte where the Go SDK allows; `testdata/tools.golden.json`
  and `testdata/zod_vectors.jsonl` pin it. Input is bounded: 1,000 items per
  list argument, 50 calls per request.
- **New agent-reachable rules go in `ops`**, never in a tool, so the site and
  the agent cannot disagree. The factory agent may not edit this package.

## Notifications

haruspex sends no mail itself. It publishes one event per recipient to
Pub/Sub (`PUBSUB_TOPIC`) and the **comms** service renders and sends it, so
the fleet has one sender and one from address. The code is
`api/internal/notify`.

Publishing is one HTTPS request to Pub/Sub's REST API
(`api/internal/notify/publish.go`), with ambient Google credentials. Do not
bring back Google's Pub/Sub client library for it: that library pulls in
gRPC and the generated client for every Google API, about a gigabyte of
source and compiled output that every image build then has to download
(DECISIONS 73). The same goes for any other Google client library: check
what it costs the build before adding one.

- **The registry** is `notify/types.go`: the four event types
  (`competition.member_added`, `competition.prop_added`,
  `admin.announcement`, `admin.manual_email`), which a reader may turn off,
  and the default for each. The strings are an interface with comms and never
  change. The frontend keeps its own copy for the labels it shows,
  `web/src/lib/notifications/types.ts`; change both.
- A reader's row in `notification_preferences` exists only where they have
  actually chosen; everyone else follows the default, so **changing a default
  moves the undecided**. `TestRegistryPinsEachDefault`
  (`notify/types_test.go`) and `web/src/lib/notifications/types.test.ts` are
  the tripwires and say what to do first.
- Filtering happens in haruspex at the point of publishing
  (`notify.Preferences`); comms knows nothing about preferences. The two
  competition notices are sent after the operation commits, and a failure is
  only logged, never the operation's. The announcement and the one-to-one
  email are themselves the operation, so they report a failure to publish.
- **An announcement's publishing is detached from its request**
  (`notify/fanout.go`): a disconnect or request deadline does not cut it
  short; its own deadline (31 s per round of eight, at most two minutes)
  and `Drain` at shutdown do. Every event carries `event_id`, derived from
  the correlation id and the recipient's user id, and every failed publish
  is logged with the user id, never the address. To find who an
  announcement missed, see DECISIONS.md, 82.
- The two admin-written emails (announcement, one-to-one) are markdown,
  previewed in the browser by `web/src/lib/email-markdown.ts` (`marked`) and
  rendered by comms with the same parser and options; keep the two in step.
  No greeting is merged in: the admin writes it.
- Each recipient gets an HMAC-signed unsubscribe link (keyed by `JWT_SECRET`;
  no expiry, no session, one reader and one type; `notify/unsubscribe.go`).
  Links in mail already sent keep working. It comes in two forms, and the
  difference matters: the `/unsubscribe` page only **asks** (it checks the
  token with `GET /api/v1/unsubscribe-preview`, which writes nothing), and is
  what the footer prints, because scanners and prefetchers follow links in
  mail; `POST /api/unsubscribe` **acts**, and is what a mail client's own
  one-click button uses (RFC 8058).

## Keeping the frontend and the server in step

Three checks, all run on every pull request, hold the two halves to one
contract. They are why the frontend can be changed with confidence.

1. **Generated types.** `web/src/api/types.gen.ts` is generated from the Go
   wire types by `api/cmd/gentypes`. Never edit it by hand (the factory
   agent, which cannot run the generator, is the one exception). `make types`
   regenerates it; `make types-check` in CI, and `TestCommittedFileIsCurrent`
   in `cmd/gentypes`, fail with a diff when it is stale. The generator copies
   Go doc comments into the TypeScript and refuses a timestamp member the
   client would not revive.
2. **Mock truth.** The MSW handlers in `web/src/mocks/`, which every frontend
   test runs against, may not say anything the real server does not.
   `e2e/mock-truth.e2e.ts` (part of the smoke suite) sends the same requests
   to the real server and to every mock handler and compares status, JSON
   shape, nullability (allowed only where `types.gen.ts` says `| null`) and,
   for refusals, the exact error code and message. Every real route must have
   a mock handler and a case in its `CASES`. Never bend a mock to a server
   bug, or the server to a mock.
3. **The route list.** `api/internal/api/testdata/routes.json` lists every
   `/api/v1` route the Go code registers. `TestRouteListIsCurrent` fails when
   they differ; regenerate it with

   ```bash
   cd api && UPDATE_ROUTE_LIST=1 go test ./internal/api -run TestRouteListIsCurrent
   ```

   The mock-truth check then fails until the new route has a mock handler and
   a case.

Also in this family: `api/internal/api/wire_shapes_test.go` drives the real
handlers and checks each response has exactly the generated members, and
fails if a registered response type is never seen.

**Changing what an endpoint sends or accepts**, in one pull request:

1. Change the Go type in `api/internal/ops/types_<domain>.go` (and the
   operation and store code behind it).
2. Run `make types` and commit `web/src/api/types.gen.ts`.
3. Update the mock handlers and builders in `web/src/mocks/` to answer
   exactly as the server now does: status, members, nullability, wording. A
   new `apiError(...)` refusal in a mock needs a case in `CASES` in
   `e2e/mock-truth.e2e.ts` that produces it.
4. Update the frontend: the hook in `web/src/api/hooks/`, its query keys and
   `...Invalidates` list, and the components.
5. A new or removed route: regenerate `routes.json`, add the mock handler and
   a `CASES` entry (with seed rows in `seedMockTruth` in
   `e2e/support/seed.ts` if it writes), and give a new response type a case
   in `wire_shapes_test.go`.
6. Update `docs/rewrite/API.md`, the contract.

## Content security policy

Every response carries one. Anything that is not a page (API, MCP, health,
errors) gets `default-src 'none'`. The frontend's pages
(`api/internal/web/web.go`, `WithPolicy`) get: scripts only from this site;
styles from this site and inline (every sheet injects its own); images from
this site, `data:`, `blob:` and the origins in `CSP_IMG_SRC`; requests only
to this site and the origins in `CSP_CONNECT_SRC`; forms may end at this site
or identity (from `IDP_PUBLIC_URL`); no frames, no objects, and the page may
not be framed.

- `CSP_IMG_SRC` and `CSP_CONNECT_SRC` are space-separated origins
  (`https://host[:port]`), set per environment in
  `k8s/haruspex-{staging,prod}/configmap-env.yaml`. `CSP_IMG_SRC` must equal
  identity's `STORAGE_PUBLIC_URL` for that environment, or avatars stop
  loading; `CSP_CONNECT_SRC` is Sentry's ingest origin. Unset, as locally,
  the page reaches only this site.
- So frontend code cannot load a script from elsewhere, run an inline
  script, or call another host. Reaching a new outside origin is a change to
  both configmaps, made by a person.
- This is the wall behind letting frontend changes merge unread
  (DECISIONS.md, 63). It does not stop a page navigating elsewhere, or an
  unread change acting as the reader through the API.

Every response also carries `X-Content-Type-Options: nosniff`,
`Referrer-Policy: same-origin` and, when `NODE_ENV=production`,
`Strict-Transport-Security` for this host alone (`setSecurityHeaders` in
`cmd/haruspex/server.go`). The referrer policy is not `no-referrer` because
that hides nothing more from other sites and makes a browser send
`Origin: null` with a form posted to this one.

## Frontend conventions

### Data layer

- **One typed client.** All server state goes through `web/src/api/`.
  `client.ts` is the only `fetch`; paths are relative to `/api/v1`; success
  is the bare result; every failure is thrown as an `ApiError` with the
  envelope's message verbatim.
- **Types** come from `types.gen.ts`, never written by hand anywhere else.
- **One hook per endpoint**, in `api/hooks/<resource>.ts`. Queries use
  TanStack Query with keys from `api/keys.ts` (`[resource, ...ids,
  filters?]`, with an `all` prefix per resource), take their parameters then
  `{ enabled }`, and hold back while an id is `undefined`. A mutation is a
  plain function of one argument plus an exported `<name>Invalidates` list of
  keys; a component passes both to `useServerAction(fn, { invalidates })`,
  which keeps the old hook's result shape and toasts.
- **Access.** The API is the authority. A 401 on a read sends the reader to
  `/login?redirect=...`; a 401 on a write shows "You've been signed out. Sign
  in again to send this." and keeps the form's input; a 403 or 404 shows the
  refusal sheets (`ApiErrorPage`). Sign-out and impersonation go through
  `resetSession` in `api/query-client.ts`.
- **Mocks and tests.** Each `web/src/mocks/<domain>.ts` exports `*Handlers()`
  factories callable with no arguments, built with `apiPath` and `apiError`,
  and collected in `defaultHandlers`. Test a page through the whole app with
  `renderApp(path, { handlers })`; a request no handler answers fails the
  test. Hook tests use `api/hooks/test-utils.tsx`; a test that needs a
  refusal builds it with `failEndpoint`.
- **Pages** are rows in `routes/route-table.tsx` plus a file under `pages/`.
  A new route also needs an entry in `e2e/routes.e2e.ts`.

### Forecasts owed: the notice and the forecasting run

A reader "owes" a prop when it is open for forecasting, not voided, and has
none of their forecasts. `web/src/lib/owed-forecasts.ts` is the one place
that says so (`isOwed`, `owedIn`); the dashboard, the competition overview
and the run all use it, so their counts cannot disagree. There is no
endpoint for it: the dashboard reads each live competition's props
(`usePropsWithUserForecastsFor`, the same query keys the run reads) and
counts.

- **The notice** (`components/dashboard/forecast-nudge.tsx`). On landing, a
  reader who owes forecasts gets a dialog for one competition, the one whose
  forecasts close soonest (`pickNudge`). It opens once: putting it away, or
  following it, is remembered per competition in `localStorage`
  (`nudge-cadence.ts`). Each season that still needs forecasts has a
  “Forecast N remaining” link in its row, with the season's closing date
  when available.
- **The run** (`/competitions/:id/forecast`, `components/forecast-run/`).
  One open prop at a time. The order is fixed when the page first has the
  props: a refetch after a save updates each prop but never reorders the run
  or drops the prop on screen. Record saves through the same mutations as the
  open-props page, with the success toast off (`showSuccessToast: false` on
  `useServerAction`); the line under the card is the receipt. Choice props
  reuse `useChoiceForecastEntry` and its rules.
- **In tests**, the default mock data has the member owing forecasts, so a
  test that renders `/` gets the dialog over the page, and Radix hides
  everything behind a dialog from role queries. Pass a handler that answers
  `/props/with-forecasts` with `[]` (see `owesNothing` in
  `pages/home-page.test.tsx`) unless the notice is what is being tested.

### Dates and timezones

All dates render in the **browser's** timezone. `getBrowserTimezone()`
(`web/src/hooks/getBrowserTimezone.ts`) reads
`Intl.DateTimeFormat().resolvedOptions().timeZone`; `web/src/lib/time-utils.ts`
(`formatDate` / `formatDateTime`) does the formatting and defaults to `UTC`
when no timezone is passed. Prefer the `LocalDate` component
(`web/src/components/local-date.tsx`) over calling the formatters directly.

- **Timestamps arrive as strings and become `Date`s in one place**: `request()`
  in `api/client.ts` calls `reviveDates` (`api/dates.ts`) on every response,
  by member name (ending `_at` or `_date`, or `as_of` or `start`; others go
  in `EXTRA_DATE_KEYS`). Components receive real `Date`s. Never parse a date
  above the client.
- The date pickers on the competition and prop forms show and take UTC.
- **There is deliberately no per-user timezone preference.** A DB-backed
  version (a `timezone` column on `users`, a settings UI, a
  timezone-constants file) was designed and rejected in favour of browser
  detection, which shipped in #109. Do not re-propose it: there is no
  `timezone` column, no migration, and no `useUserTimezone` hook.

### Design language

The app is set in a **risograph print language**: paper and ink rather than
cards and shadows, hairline rules, square corners, uppercase-mono "kicker"
labels, and figures in tabular mono. Every route has been converted; treat
what is there as the reference and extend it rather than starting a new
vocabulary.

**Foundations**

- **Fonts**: Archivo (`--font-archivo`) for text, Roboto Mono
  (`--font-roboto-mono`) for labels and figures. They are self-hosted: the
  `@fontsource-variable` packages are imported in `web/src/main.tsx` and the
  variables declared in `web/src/fonts.css`. Geist is still declared there
  and is what `font-sans` resolves to on the few surfaces that have no sheet
  of their own.
- **Tokens**: four inks on `:root` and `.dark` in `web/src/globals.css`:
  `--riso-paper` (the stock), `--riso-ink`, `--riso-red`, and
  `--riso-red-text` (the per-edition legible red; use it for text and for
  anything text is knocked out of). `--riso-red` does not change between
  editions. The older shadcn tokens (`--primary`, `--muted`, ...) still exist
  for the handful of vendored primitives that read them; they are not the
  design.
- **Sheets**: each surface scopes its CSS under a short class and injects it
  with `<style dangerouslySetInnerHTML>`: `.hxp` (prop lists, admin tables:
  the shared one, `web/src/components/prop-list/sheet.tsx`), `.hxc`
  (competition overview, `components/competition-view/sheet.tsx`), `.hxd`
  (dashboard, `components/dashboard/`), `.hxs` (standings,
  `components/standings/`), `.hxl` (login, `pages/login/login-sheet.tsx`),
  `.hx3` (the signed-out landing page, `components/signed-out-landing.tsx`),
  `.hxf` (the form vocabulary, `components/form-sheet/` and globals),
  `.hxr` (the forecasting run, `components/forecast-run/sheet.ts`),
  `.hxload` / `.hxstop` (loading and refusal, `components/stop-sheet/`). A
  sheet re-declares local aliases (`--paper`, `--ink`, `--rule`,
  `--ink-muted`, ...) from the riso tokens. The app renders straight into
  `<body>`, not a wrapper div, because sheet CSS is written against that DOM.
- **Shared marks**, in `web/src/globals.css` and deliberately unlayered:
  `.riso-nav`, `.riso-dialog*`, `.riso-menu*`, `.riso-stamp` (a season's
  state), `.riso-cal` / `.riso-clock` (the date pickers), `.riso-banner`,
  `.riso-toast`, `.riso-pick`, `.riso-md-link`, `.riso-seg` (a segmented
  filter bar), `.riso-nudge*` (the forecasts-open dialog), and the whole
  `.hxf` form vocabulary (`.field`,
  `.choose`, `.picker`, `.submit`, `.quit`).

**Rules**

- **Flat**: depth is a hairline, never a shadow, and nothing is rounded.
- **Two rule weights, two meanings**: 2px ink opens a section, a 1px hairline
  separates two items.
- **Numerics are mono + tabular**: scores, counts, ranks, percentages.
- **Kickers**: section and field labels are uppercase mono, about
  0.625-0.6875rem at 0.12-0.16em tracking.
- **Red is the second ink**, and it is spoken for: "this is you", "this
  failed", "this is still live". Do not spend it on decoration.
- **No raw Tailwind palette colours** (`bg-green-100`, `text-red-600`)
  anywhere.

**Three traps, all of which have cost time**

- **A backtick inside an injected CSS string terminates it**, including in a
  CSS comment. Inside a `*Css` template literal, write a class name plainly
  (.riso-seg), never in backticks.
- **Radix portals dialogs, menus, popovers and toasts to `document.body`**, so
  a rule scoped under a page class can never reach them. Anything inside a
  portal is styled by a `.riso-*` class in globals.
- **A sheet must inject every `*Css` it imports.** Forgetting silently yields
  an unstyled control rather than an error.

There is no Storybook in `web/`; components are tested with Vitest and
Testing Library against the mocks.

## Error monitoring

- **Server**: Sentry (`sentry-go`, `api/cmd/haruspex/sentry.go`) starts only
  when `SENTRY_DSN` is set and `SENTRY_ENABLED` is not `false`. It reports
  panics only, with the body, query, cookies and `Authorization` stripped;
  ordinary 500s are logged, not sent. The release is the short SHA stamped in
  at build time (`-X main.release`).
- **Browser**: `@sentry/react`, set up in `web/src/lib/sentry.ts` before the
  first render. The DSN (`VITE_SENTRY_DSN`) and release
  (`VITE_SENTRY_RELEASE`) are inlined at build time; the Dockerfile supplies
  the shared public DSN. The environment comes from the hostname at run time.
  Without a DSN (local development, tests) nothing is initialised. Events go
  straight to Sentry, so its ingest origin must be in `CSP_CONNECT_SRC`. The
  navbar's bug button sends Sentry feedback.
- **Source maps** are uploaded in a Docker stage of their own (`sourcemaps`).
  The frontend build writes hidden maps when `SENTRY_SOURCEMAPS=1`; the next
  stage starts from the installed dependencies, uploads the maps with the
  Sentry CLI using `SENTRY_AUTH_TOKEN` (an argument of that stage only), and
  deletes every `.map` before the image is assembled, so browsers are never
  served one. The frontend build must never see the token: it runs the
  frontend's own code, some of which the factory merges unread. Do not add a
  Sentry upload plugin to `web/vite.config.ts`.

## The software factory

Issues labelled `factory`, and dependency bumps, become pull requests written
by an agent and can merge to `main` (so to staging) with nobody reading them;
the README's "The software factory" has the whole flow. What matters when
editing here:

- **Bot pull requests are held to an allowlist** in `.github/guard/policy.ts`,
  enforced by the required `Guard` check on any pull request a bot opened or
  carries a bot's commit. The agent may edit `.ts`, `.tsx` and `.css` under
  `web/src/`, and `.go` under `api/internal/{rules,ops,store,api,notify}/`;
  at most 25 files and 800 changed lines. It may add new test files beside
  the code, but not edit, rename or delete an existing test, fixture, mock or
  shared test helper. The plain `.ts` files directly in `web/src/mocks/`
  (not `server.ts`) are the exception: it may edit them, because the
  mock-truth check compares them with the real server. Everything else is out
  of reach: the other Go packages (`auth`, `db`, `httpx`, `mcp`, `config`,
  `schema`, `web`, `testdb`) and `api/cmd`, migrations, dependencies,
  configuration, documentation and CI. To change those, open a pull request
  of your own.
- **Which changes merge unread** is `.github/guard/sensitive.ts`: the
  frontend and the pure rules may; `ops`, `store`, `api` and `notify` wait for
  the owner. Within the unread areas a file still waits when it starts doing
  something the rest does not: in the frontend, its own network calls, raw
  markup, cookies, navigation by hand, Node or build-time APIs, new outside
  addresses, imports from outside `web/src`, or edits to `api/client.ts`; in
  the rules, any access decision, impure import, package-level variable or
  `init`. A sheet's `dangerouslySetInnerHTML={{ __html: someCss }}` is
  recognised; anything else injected that way waits.
- **Existing tests are how the owner pins behaviour** against the agent. A
  test that looks odd, especially one named "SURPRISE", may be pinning a
  known quirk on purpose; change it deliberately, with the fix it guards.
- **The agent cannot add or remove an endpoint**: that needs `routes.json`,
  which is test data. It edits `types.gen.ts` by hand to match what the
  generator would write, and must update the mocks to match; CI checks both.
