# Haruspex

A web application for predicting the likelihood that certain events will
happen in the coming year. Check it out at [haruspex.fyi](https://haruspex.fyi).

The idea is inspired by Philip Tetlock's
[Good Judgment Project](https://en.wikipedia.org/wiki/The_Good_Judgment_Project)
and book _Superforecasting_.

## What's in here?

A Go server and a React frontend, built into one image and served from one
origin:

| Path | What |
|---|---|
| `api/` | The Go server: the JSON API at `/api/v1`, sign-in, the MCP server at `/mcp`, and the built frontend |
| `web/` | The frontend: Vite, React, TypeScript |
| `db/` | The database migrations and the Node runner that applies them |
| `e2e/` | The Playwright smoke suite, run against the real server |
| `k8s/` | Kubernetes manifests for staging and prod |
| `.github/`, `tests/guard/` | CI and the software factory |
| `docs/` | Design documents |

`CLAUDE.md` describes the code in detail: every package, the conventions, and
how the two halves are kept in step.

## Quick start

You need Go (the version in `api/go.mod`), Node 24 (`.nvmrc`) and Docker.

```bash
# A local copy of prod's database on 127.0.0.1:2345, with app_user and the
# grants the migrations give it. Needs ADMIN_DATABASE_URL, a connection string
# that can pg_dump prod, in .env.prod.
docker compose --env-file .env.prod -f local-pg-container.yaml up

# Bring it up to the migrations in db/migrations, as the owner.
npm ci
DATABASE_URL='postgresql://admin:admin_pw@localhost:2345/forecasting' npm exec kysely migrate up

# The server, as app_user. There is no .env loading: export the variables.
cd api
export DATABASE_URL='postgresql://app_user:app_user_pw@localhost:2345/forecasting'
export IDP_BASE_URL='...' IDP_PUBLIC_URL='...' IDP_AUDIENCE='ethanswan:haruspex'
go run ./cmd/haruspex

# The frontend, in another terminal from the repository root. Vite proxies
# /api, /oauth, /mcp and /.well-known to the server on :3000; open the URL
# it prints.
cd web
npm ci
npm run dev
```

Signing in also needs `IDP_CLIENT_ID`, `IDP_CLIENT_SECRET` and `APP_BASE_URL`,
with `${APP_BASE_URL}/oauth/callback` registered for that client in identity.
`CLAUDE.md` lists every environment variable.

## Commands

| Where | Command | What |
|---|---|---|
| `api/` | `gofmt -l .`, `go vet ./...` | Formatting (must print nothing) and vet |
| `api/` | `go test ./...` | Go tests; the database ones start Postgres in Docker and skip without it |
| `api/` | `go run ./cmd/haruspex` | The server |
| `web/` | `npm run dev` | Vite dev server |
| `web/` | `npm run lint`, `npm run typecheck`, `npm test`, `npm run build` | Frontend checks and build |
| root | `make types`, `make types-check` | Regenerate, or check, `web/src/api/types.gen.ts` from the Go types |
| root | `npm run lint`, `npm run typecheck`, `npm run test:guard` | The tools package (`db/`, `e2e/`, `k8s/`, the factory's rules); the tests need no Docker |
| root | `npm run build:migrate` | Build the migration runner into `dist/migrate/` |
| root | `npm run test:e2e` | The smoke suite (Docker, Go and `web/node_modules`; `npx playwright install chromium` once) |

## How is it deployed?

A push to `main` builds one image in Google Cloud Build (the `haruspex-build`
trigger, `cloudbuild.yaml`):
`us-central1-docker.pkg.dev/ethans-services/containers/haruspex:<short-sha>`.
It holds the Go server, the built frontend and the migration runner, and
nothing environment-specific: each environment's settings come from its
configmaps at run time. ArgoCD's image updater deploys each new build to
staging on its own, and migrations run as part of that deploy. Production
moves only when the owner promotes it:

```bash
bif status haruspex -v   # what each environment runs
bif promote haruspex     # move prod to staging's image
```

Staging is at `staging.haruspex.fyi`, reachable only on the tailnet. The
Kubernetes manifests are different: ArgoCD syncs both environments from
`main`, so a manifest change reaches prod as soon as it merges, and only the
image waits for `bif promote`. Bifrost preview environments build from
`cloudbuild-preview.yaml` (tagged `preview-<sha>`, so they never deploy to
staging) and get their own Neon branch cut from staging's.

Source maps for browser errors are uploaded to Sentry during the main build,
in a Docker stage of their own that the frontend build cannot see; previews
upload nothing. `CLAUDE.md` ("Error monitoring") says why.

### Rolling back

- **Prod**: in the bifrost UI, **Roll back** on haruspex to an earlier tag.
  That re-points the same ArgoCD image override `bif promote` writes.
- **Staging** follows the newest build on `main`, so the image updater undoes
  a manual rollback. Revert the commit on `main` instead.
- **Across a migration**, an older image refuses to start, because the
  database is ahead of its build (see "The startup migration check"). Roll
  forward, or write a down-migration and migrate down by hand first.

### Migrations

#### How do I make a new migration?

Create a migration with a relatively descriptive name, which will be embedded
in the filename. For consistency, use dashes instead of underscores or spaces.
From the repository root:

```bash
npm exec kysely migrate make <migration-description>    # new file in db/migrations/
```

Then regenerate the three files that list or embody the migrations, and commit
them alongside it:

```bash
node db/scripts/generate-migration-manifest.ts   # db/runner/manifest.ts, for the runner
(cd api && go generate ./internal/schema)        # api/internal/schema/manifest_gen.go, for the server
node db/scripts/dump-test-schema.ts              # api/internal/testdb/schema.sql, the Go tests' database (needs Docker)
```

A migration that creates a table or view must also grant `app_user` what the
server needs on it, guarded on the role existing; nothing is granted to it by
default. `CLAUDE.md` ("Adding a migration") has the pattern, and
`TestEveryRelationIsGrantedToAppUser` fails when the grant is missing.

If you forget one, CI fails: `db/runner/manifest.test.ts` and
`npm run build:migrate` for the runner's manifest, `TestManifestIsCurrent` for
the server's, `TestCheckPassesAgainstTheSnapshotAsAppUser` for `schema.sql`.
The image build also regenerates `manifest_gen.go` and refuses to continue if
it differs from the committed one.

Migrations are still TypeScript run by kysely, as they were under the Next.js
app (`docs/rewrite/DECISIONS.md`, 6): the migration files cannot rebuild the
database from nothing, so moving the history to a Go tool needs a schema dump
of the real database first.

#### How do I run new migrations?

**Staging and prod run them on deploy**: a `migrate` initContainer applies
them before the server starts (see "Staging and prod" below). Merging a
migration is enough: it reaches staging with the next build and prod when
that build is promoted.

For any other database (your local copy, say), as its owner:

```bash
DATABASE_URL='...' npm exec kysely migrate up
```

#### The startup migration check

**The server refuses to start when its database's schema doesn't match the
migrations it was built with.** The check runs once per boot, from
`api/cmd/haruspex/main.go`, and lives in `api/internal/schema`.

It compares the migration names recorded in the database's `kysely_migration`
table against `api/internal/schema/manifest_gen.go`, a generated, committed
list of the migrations the build knows about. Any difference in either
direction is fatal:

- **Database behind the code**: a migration was added but never run. This is
  the case bifrost preview environments hit constantly: a preview's Neon
  branch is cut from staging's schema, so a branch that adds a migration
  produces a preview whose database is behind its code.
- **Database ahead of the code**: an older image rolled back onto a newer
  schema. Just as wrong, and just as worth catching.

On a mismatch the server logs "Refusing to start: the database schema does not
match this build", prints what the build expects, what the database has and
which migrations differ, and **exits non-zero**, which keeps the pod out of
rotation while the old pods carry on.

**The check never applies migrations.** Running them is a separate step: in
staging, prod and previews the `migrate` initContainer does it before the
server starts; anywhere else it is `DATABASE_URL='...' npm exec kysely migrate
up`. Failing loudly at boot is far easier to debug than discovering a missing
column at runtime, from whichever query happens to touch it first.

It fails closed everywhere, including local development: a local database
that hasn't been migrated stops `go run ./cmd/haruspex` at start. Run the
migrations against it, or re-copy prod with `local-pg-container.yaml`, since
prod is migrated.

##### Why generated manifests instead of reading `db/migrations/`?

The runtime image has no migrations directory. The server needs only the
names, so they are compiled into it from `manifest_gen.go` (written by
`api/cmd/genmanifest`). The runner carries the migrations themselves, compiled
into its bundle, and checks that set against `db/runner/manifest.ts` and the
database against the same list afterwards. Both lists are committed rather
than produced by a build, so tests, lint and type checks work on a fresh
checkout. The checks listed under "How do I make a new migration?" buy back
the guarantee that they cannot drift from `db/migrations/`.

#### The startup role check

**The server also refuses to start when the database role it connects as is
exempt from row-level security**, because every authorization rule lives in
row-level security policies and nothing is `FORCE ROW LEVEL SECURITY`. A
superuser, a role with `BYPASSRLS`, and the owner of the tables (or a role
that inherits the owner's privileges through membership) all skip every
policy without an error, so every private competition would be visible to
everyone. The pod carries two secrets that both arrive as `DATABASE_URL`:
the owner's, for the `migrate` initContainer
(`haruspex_<env>_migrate_database_url`), and `app_user`'s, for the server
(`haruspex_<env>_database_url`). This check is what catches the two being
swapped.

It runs right after the migration check, from `api/cmd/haruspex/main.go`, and
lives in `api/internal/db/role.go`. It asks about whichever role the
connection is (`current_user`), so a properly restricted role under another
name passes. On a refusal it logs "Refusing to start: the database role is
exempt from row-level security", prints the role and every reason (with each
table and its owner), and exits non-zero; a database error while asking is a
refusal too. On success it logs the role name, so a deploy's logs show which
role the server runs as. Like the migration check, it fails closed everywhere,
local development included; `local-pg-container.yaml` creates `app_user` for
exactly this.

#### Applying migrations from inside the image

The check above refuses to start a server whose database is behind. Something
has to be able to move that database forward, and in a deployed environment
that something cannot be a laptop: every staging, prod and bifrost preview pod
runs an **initContainer** that brings the schema up to date before the server
starts. (A preview cuts its own Neon branch from staging first, so it is the
one that most often has a migration to apply.)

`npm exec kysely migrate up` cannot do that job: the image carries neither
`kysely-ctl` nor `tsx`, so nothing in it can load a `.ts` migration. So the
migrations are **compiled into the image at build time**:

- `db/scripts/build-migration-runner.ts` generates an entry point with one
  static import per file in `db/migrations/`, and esbuild bundles it, together
  with `db/runner/runner.ts`, `kysely` and `pg`, into a single self-contained
  `dist/migrate/index.js`. This is `npm run build:migrate`, run by the
  Dockerfile's `migrate` stage.
- The Dockerfile copies that directory to `/app/migrate`. The bundle resolves
  no packages at run time. Node is in the image for this runner and nothing
  else; the server is a static Go binary.

**The initContainer command is:**

```
["node", "/app/migrate/index.js"]
```

It reads `DATABASE_URL` from the environment and drives kysely's own
`Migrator`. That is **not** the server's `DATABASE_URL`: the initContainer is
given the database owner's connection string on Neon's direct host, because
the app's role cannot change the schema and the runner refuses Neon's pooled
`-pooler` host (see "Staging and prod" below; in a preview, bifrost supplies
it). It applies migrations and does nothing else: no schema inspection, no
repair, no "this database looks new so...". Every decision about what to
apply is kysely's.

**Exit codes are the whole contract**, because an initContainer that exits 0
without migrating would let a broken server start:

- `0`: every migration applied (or already applied) *and* the database then
  passes the same check the server makes. The runner re-uses
  `verifyMigrations` (`db/runner/check.ts`) as a post-condition, so "the runner
  succeeded" and "the server's schema check will pass" cannot come apart. (The
  server makes other checks at start, of its configuration and its database
  role, which the runner does not.) Nothing to do logs
  `Already up to date (<n> migrations).`
- `1`: `DATABASE_URL` unset or on Neon's pooled host, database unreachable, a
  migration failed or waited too long for a lock, the database is ahead of the
  build (kysely refuses a migration table holding names it doesn't know), or
  the compiled set is not the manifest.

##### Staging and prod

Every Haruspex pod in staging and prod starts with an initContainer named
`migrate` (in each environment's `deployment-patch.yaml`, not the base:
bifrost builds previews from the base and adds its own `migrate`
initContainer), so a deploy brings its database to the build's schema with no
manual step:

- **Same image as the server**, so a build applies exactly its own migrations
  and never a newer one. A build promoted to prod migrates prod when its first
  pod starts.
- **As the database owner.** The server runs as `app_user`, which cannot
  create or alter anything, and holds only the privileges the migrations
  grant it. A new database needs the role created first, by hand, with
  `db/sql_scripts/create_app_user.sql` (only `CREATE ROLE`); the migrations
  do the rest. The initContainer reads `DATABASE_URL` from
  `haruspex-{env}-migrate-secrets`, backed by the Secret Manager secret
  `haruspex_{env}_migrate_database_url`: the `neondb_owner` connection string
  on Neon's **direct** host. kysely holds a session-level advisory lock for
  the whole run (that is what lets two pods start at once and apply each
  migration once), and Neon's `-pooler` host is PgBouncer in transaction mode,
  which does not keep session locks, so the runner refuses a `-pooler` host
  outright. That credential has its own SecretProviderClass and volume,
  mounted only by the initContainer, so it is never in the server container's
  environment or files. That is not a hard boundary: a pod has one service
  account, and the CSI driver fetches the secret with it, so code running in
  the server container could still ask Secret Manager for it. Separating it
  fully would take a migration Job with its own service account.
- **A failed migration** leaves the new pod in `Init` while the old pods keep
  serving (the rolling update never takes a pod down first at these replica
  counts). `kubectl logs <pod> -c migrate` shows what failed. kysely runs the
  whole batch in one transaction on Postgres, so a failure rolls back every
  migration in that run and the database is as it was before it. (The same
  transaction is why `CREATE INDEX CONCURRENTLY` cannot go in a migration.)
- **A migration never waits long for a table.** Changing a table needs a lock
  nothing else may hold, and Postgres queues lock requests: while a migration
  waits behind one slow query, every later query on that table waits behind
  the migration. Left alone Postgres waits forever, so one long query in the
  app would turn a deploy into an outage of that table. The runner's
  connection sets `lock_timeout` to 5 seconds (`LOCK_WAIT_MS` in
  `db/runner/runner.ts`): a migration that cannot get its lock fails, the run
  rolls back, and Kubernetes starts the initContainer again. If it keeps
  failing, something is holding the table open, and the log says how to find
  it. A migration that really needs longer can `SET LOCAL lock_timeout` for
  itself. Waiting for *another runner* is not shortened: when two pods start
  together the second waits for the first to finish.
- **Old pods only keep serving while they live.** Once a new build has
  migrated, an old pod that is recreated (a spot preemption, an eviction) runs
  the old image's runner against the newer database. kysely refuses, the
  runner says the database is ahead of the build, and that pod waits in
  `Init`. So if a migrated build's server then fails to come up, the old pods
  drain away one by one: fix it by rolling forward.
- **Rolling back** to an older image after its successor's migrations have run
  leaves the new pods refusing to start for the same reason. Roll forward
  instead, or migrate down by hand first.

`k8s/manifests.test.ts` (run by `npm run test:guard`) pins the parts a
copy-paste could break: the initContainer's image matches the server's, each
environment reads its own owner secret, the server container never sees it,
and the base carries no initContainer of its own.

##### Running it by hand

```bash
npm run build:migrate                       # writes dist/migrate/index.js
DATABASE_URL='...' node dist/migrate/index.js
```

That is exactly what the initContainer does. For everyday work against a
local database, `DATABASE_URL='...' npm exec kysely migrate up` is the shorter
path and applies the same migrations; the compiled runner exists for the
image, which has no `kysely-ctl`. Do not migrate staging or prod by hand: a
database migrated ahead of the build running against it is one the server
refuses to start on, so the next pod to restart stays down until that build is
deployed.

##### The one trap: `00000000_bootstrap`

The test database (`db/testing/migrator.ts`, used by the smoke suite and by
`db/scripts/dump-test-schema.ts`) prepends a `00000000_bootstrap` migration,
`db/testing/000000000000_create-initial-schema.ts`, which recreates the
pre-migrations baseline schema that the real production database already had.
It is **not** a migration: production's `kysely_migration` table has never
contained it, and the smoke suite and the dump script delete its row before
the server's check sees the database. If it were ever compiled into the image,
the runner would apply it and the startup check would then reject the
database the runner had just built.

Three things stop that: the build reads only `db/migrations/`; both the build
and the compiled runner itself assert that the compiled set is exactly
`db/runner/manifest.ts`; and `db/runner/runner.test.ts` checks the built
bundle for seed rows that exist only in the bootstrap file.

## The software factory

Two kinds of change reach `main`, and so staging, with nobody in the loop:
dependency updates, and small tasks handed to an AI agent by labelling an
issue. Production is never touched by any of it. Review happens at promotion.

### Handing a task to the agent

1. File an issue with the **Factory task** form. Say what should change and
   how to tell it is done. The agent reads the issue and any comments the
   repository owner adds, and nobody else's.
2. Add the `factory` label. Only the owner's label counts, and only on an
   open issue the owner wrote.
3. The agent writes the change and `haruspex-factory` opens a pull request
   from the branch `factory/issue-<n>`. If the task is unclear, too big, or
   contradicts an existing test, it changes nothing and says why on the issue,
   which gets `needs-human`.
4. If the checks fail, the agent gets up to three tries at a repair, then the
   pull request gets `needs-human`.
5. If the checks pass, the factory merges it and labels it `unreviewed`, when
   automatic merging is on and nothing in it must be read first (below).
   Otherwise it labels it `ready-for-review` and tells the owner.

When the agent declines or gets stuck on the issue, answer it in a comment and
put the `factory` label back; it starts again and reads your comment. It will
not start while the branch `factory/issue-<n>` exists from an earlier attempt:
delete the branch first. When it gives up on a pull request, add guidance on
the issue, remove `needs-human` from the pull request, and re-run the failed
checks.

### What the agent can and cannot change

It can edit `.ts`, `.tsx` and `.css` files under `web/src/`, and `.go` files
under `api/internal/rules/`, `api/internal/ops/`, `api/internal/store/`,
`api/internal/api/` and `api/internal/notify/`: at most 25 files and 800 lines
per pull request. It can add new test files beside the code (`*_test.go`,
`*.test.ts`, `*.test.tsx`), and it may edit the frontend's stand-in server
(the `.ts` files directly in `web/src/mocks/`, except `server.ts`), because CI
compares that with the real server.

It cannot change existing tests, fixtures or shared test helpers, sign-in
(`api/internal/auth`), the database layer (`api/internal/db`), the request
plumbing (`api/internal/httpx`), the MCP server (`api/internal/mcp`), the
other Go packages and commands, migrations, dependencies, configuration,
documentation, or anything under `.github/`. It cannot run code: it reads and
edits files, and CI is the first time its change executes.

These are rules in code, not instructions to the agent. They live in
`.github/guard/policy.ts`, are applied before anything the agent writes is
committed, and are applied again by the required `Guard` check on the pull
request. `Guard` holds any pull request opened by a bot, or carrying a bot's
commit, to these rules; a person's own pull request is not restricted.

### What merges unread, what waits, what is off-limits

Of what the agent may change, `.github/guard/sensitive.ts` decides what the
owner reads before it reaches staging. Labels cannot override it.

| Tier | What | Why |
|---|---|---|
| **Merges unread** | `web/src/` and `api/internal/rules/` | The API decides again who may do what, and the page's content security policy keeps it to this site; the pure rules are pinned by tests the agent cannot edit |
| **Waits for the owner** | `api/internal/ops`, `store`, `api`, `notify` | Where authorization lives. The plan is to loosen this later: every operation has a caller-matrix test the agent may not edit |
| **Off-limits** | Everything else | Blocked by `Guard` |

Inside the first tier a file still waits when it starts doing something the
rest does not. In the frontend: its own network calls, raw markup, cookies,
navigating by hand, Node or build-time APIs, an outside address it did not
name before, imports from outside `web/src`, or any change to the API client
(`web/src/api/client.ts`). In the rules: anything that decides access (prop
write access, the sign-in return path, the announcement link check), an
import that can reach outside the function, package-level state, `init`, or
anything that changes how the package's tests run.

Add `review-first` to the issue, or the pull request, to make it wait whatever
it touches.

### How the frontend and the server are kept in step

A change to what an endpoint sends or accepts must pass three checks in the
same pull request: `web/src/api/types.gen.ts` must be what the Go types
generate (`make types-check`); the mocks in `web/src/mocks/` must answer as the
real server does (the mock-truth spec in the smoke suite); and the list of
routes, `api/internal/api/testdata/routes.json`, must match the routes the Go
code registers. The agent cannot run the generator, so it edits
`types.gen.ts` by hand and CI shows it any difference. **It cannot add or
remove an endpoint**: `routes.json` is test data, which it may not edit.
Issues that need one go to a person.

### Dependency updates

Dependabot proposes updates for the three dependency sets (the root tools
package, `web/`, and the Go module in `api/`) every Monday, and only versions
at least seven days old; security updates skip the wait. Minor and patch
updates come as one grouped pull request per set; each major gets its own.

**Any bump, major included, merges once the checks and `Guard` pass**
(`docs/rewrite/DECISIONS.md`, 66), when automatic merging of bumps is on and:
every commit is a verified Dependabot commit, only dependency manifests and
lockfiles changed, and it is not labelled `needs-human` or `review-first`.
`Guard` limits a bump's `package.json` changes to the dependency sections.
Merged bumps are labelled `unreviewed` too.

When a bump breaks the checks, the agent gets up to three tries at fixing the
code that calls the new versions. It may not touch tests or the manifests, or
add tests. A bump the agent has pushed a fix to always waits for the owner.

Dependabot also proposes new versions of the GitHub Actions the workflows use
and of the Dockerfile's base images (`node`, `golang`). Those pull requests
change workflows or the Dockerfile, so `Guard` fails on them and they are
never merged automatically: once `PR Checks` passes they are labelled
`ready-for-review`, and the owner reads them and merges past `Guard`. A
`golang` one must be taken together with `api/go.mod`'s `go` line (the image
build fails if the two name different minor releases).

The Go toolchain is pinned by `api/go.mod`'s `go` line, which CI and the image
both follow, and which Dependabot does not raise. The `Vulnerability Scan`
workflow (`govulncheck.yml`) runs every Monday, after each merge and on
pull requests that change `api/go.mod` or `api/go.sum`; when it reports a
standard-library vulnerability, raise the `go` line to the patch release it
names. It is not a required check, so a new advisory blocks nothing.

### Before promoting to production

Read what merged without a reader, then remove the label from each:

```bash
gh pr list --state merged --label unreviewed
```

### Switches and labels

| Name | What it does |
|---|---|
| `FACTORY_AUTOMERGE_ISSUES` (repository variable) | `true` lets the factory merge the agent's green pull requests. Otherwise it only announces them. |
| `FACTORY_AUTOMERGE_BUMPS` (repository variable) | The same, for dependency updates. |
| `factory` | On an issue, by the owner: start the agent. |
| `review-first` | On an issue or pull request: never merge it automatically. |
| `needs-human` | The agent stopped. Removing it from a pull request lets the agent try again. |
| `ready-for-review` | Green, and waiting for a person to merge. |
| `unreviewed` | Merged by the factory; nobody has read it yet. |

### What it needs to run

- The `haruspex-factory` GitHub App, installed on this repository with
  contents and pull-request write access and actions read access. It has no
  access to workflows or issues. Its ID is in the variable `FACTORY_APP_ID`
  and its private key in the secret `FACTORY_APP_KEY`.
- The secret `CLAUDE_CODE_OAUTH_TOKEN`, made with `claude setup-token`. It
  lasts a year; when it lapses the agent step fails with a 401.
- The `main` ruleset requiring `Guard`, `PR Checks` and `Smoke`.

### Where it lives

| File | Role |
|---|---|
| `.github/workflows/issue-agent.yml` | A labelled issue becomes a pull request. |
| `.github/workflows/issue-fix.yml` | Repairs, and the merge-or-announce decision. |
| `.github/workflows/factory-agent.yml` | The confined agent run both of those call. |
| `.github/workflows/bump-fix.yml` | The same loop for dependency updates. |
| `.github/workflows/guard.yml`, `.github/guard/policy.ts` | What a bot may change, and the check that applies it. |
| `.github/guard/sensitive.ts`, `.github/guard/merge-review.ts` | What must be read before it merges. |
| `.github/workflows/pr-checks.yml` | `PR Checks` and `Smoke`, which every pull request must pass. |
| `.github/dependabot.yml` | What Dependabot proposes, and when. |
| `.github/workflows/govulncheck.yml` | The weekly vulnerability scan of the Go server; not a required check. |
| `tests/guard/` | Tests of the rules (`npm run test:guard`). |

The reasoning behind the design is in
`docs/superpowers/specs/2026-11-27-factory-issue-agent-design.md`, and the
owner's decisions for the Go layout in `docs/rewrite/DECISIONS.md`, 54-55 and
62-67.

## MCP server

`/mcp` lets an agent read and write props as the signed-in reader (see the MCP
section of `CLAUDE.md`, and `docs/superpowers/specs/2026-11-19-mcp-server-design.md`).
It needs `MCP_RESOURCE_URL` (set in each overlay's `configmap-env.yaml`) and
`IDP_PUBLIC_URL`; without either it answers 503.

identity must know the resource: **both** URIs, registered in **each**
identity database, prod's and staging's (four registrations in all), because
staging's identity database is periodically overwritten by a copy of prod's
and a registration made only there is wiped by the next copy. The commands,
run against each database:

```bash
identity-cli resource create --uri https://haruspex.fyi/mcp --name "Haruspex" \
  --scope "haruspex:read=Read competitions and props" \
  --scope "haruspex:write=Add and resolve props" --dynamic-clients

identity-cli resource create --uri https://staging.haruspex.fyi/mcp --name "Haruspex (staging)" \
  --scope "haruspex:read=Read competitions and props" \
  --scope "haruspex:write=Add and resolve props" --dynamic-clients
```

Sign in once to the site in the same environment, with the account you will
connect as, before connecting; an unknown user gets 403. Then:

- **Staging** is reachable only from the tailnet (as is staging identity), so
  claude.ai cannot test it. From a tailnet machine:
  `claude mcp add --transport http haruspex-staging https://staging.haruspex.fyi/mcp`
- **Prod**: add `https://haruspex.fyi/mcp` as a custom connector in claude.ai.

Revoking an MCP grant takes effect when its access token expires, not at
once: `/mcp` verifies tokens locally and does not introspect them.

## Design documents

| Document | What |
|---|---|
| `docs/rewrite/DESIGN.md` | How the Go server and the frontend are built |
| `docs/rewrite/DECISIONS.md` | Every call made in the rewrite, and the owner's decisions |
| `docs/rewrite/API.md` | The HTTP contract between `api/` and `web/` |
| `docs/rewrite/CONVENTIONS.md` | Working rules for the rewrite's builders |
| `docs/rewrite/CUTOVER.md` | The cutover from the Next.js image, and rolling back |
| `docs/rewrite/notes/` | One note per part of the build: the patterns to copy and what was verified |
| `docs/rewrite/inventory/` | What the old Next.js app did, quirks included: the specification |
| `docs/superpowers/specs/`, `docs/superpowers/plans/` | Earlier designs: the factory, MCP, deploy-time migrations, choice and voided props |
| `docs/schema.png` | A diagram of the database schema |
