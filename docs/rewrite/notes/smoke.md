# Smoke suite on the new stack: running note

## State (2026-11-28)

The Playwright suite (`e2e/`) runs against the rewrite: the Go server built
from `api/`, serving the frontend built from `web/`, against a Testcontainers
Postgres and a stub identity provider. `npx playwright test` from the
repository root passed twice in a row on spare ports
(`E2E_APP_PORT=3200 E2E_IDP_PORT=3201`; something else held 3100):
**70 passed, 2 `fixme`** (findings F1 and F2 below), 0 failed. Each run took
about 121 s wall clock (global setup 3 s with warm Go and Vite caches; a
frontend rebuild adds a few seconds). After each run nothing listened on
either port, no `haruspex-e2e-*` binary directory was left in `$TMPDIR`, and
the harness's Postgres container was gone; its Ryuk reaper exits on its own
within about a minute of the last run.

Also done here: `HOST` in `api/internal/config` (with tests) and its use in
`api/cmd/haruspex/main.go`; stale-bundle recovery in `web/src/main.tsx` via
`web/src/lib/stale-bundle.ts` (with a unit test). `gofmt`, `go vet`,
`go test` pass for `internal/config` and `cmd/haruspex`; `npm run typecheck`,
`npm run lint`, `npm test` (85 files, 996 tests) pass in `web/`; root
`npx tsc --noEmit` and `npx eslint e2e playwright.config.ts` are clean.

## How to run it

```
npx playwright install chromium          # once
npx playwright test                      # from the repository root
E2E_APP_PORT=3200 E2E_IDP_PORT=3201 npx playwright test   # if 3100/3101 are busy
```

Needs Docker, Go (as pinned in `api/go.mod`) and `web/node_modules`
(`npm install` in `web/`). Nothing contacts the network beyond Docker pulling
`postgres:16-alpine` and Testcontainers' reaper image.

| Variable | Default | Effect |
|---|---|---|
| `E2E_APP_PORT` / `E2E_IDP_PORT` | 3100 / 3101 | The app's and the stub's ports. Both must be free on 127.0.0.1 **and** ::1 |
| `E2E_WEB_BUILD` | `auto` | `auto`: run `npm run build` in `web/` when `web/dist/index.html` is missing or older than anything under `web/src`, `web/public`, `web/index.html`, `web/package.json`, `web/package-lock.json`, `web/vite.config.ts`, `web/tsconfig.json`. `always`: every run. `never`: use `web/dist` as it is (fails if absent); for CI that builds in an earlier step |
| `E2E_SERVER_BINARY` | unset | Run this server binary instead of building one (CI may build once; also how to keep testing while a package in `api/` is mid-edit). Never deleted by the harness |

The frontend build runs with `VITE_SENTRY_DSN=""` and without
`SENTRY_AUTH_TOKEN`, and retries once (another task may be replacing
`types.gen.ts` mid-build). The Go build retries twice, 15 s apart.

## How the harness works now

`e2e/global-setup.ts`, in order:

1. `clearEarlierRun()`: refuse if another run's runner is alive (pidfile
   `e2e/.state/pids.json`, pid and start time); stop a leftover server; remove
   a leftover binary directory; wipe `e2e/.state/`.
2. Both ports free on 127.0.0.1 and ::1.
3. **Builds**, before anything is started: the frontend (rule above), then
   `go build -o $TMPDIR/haruspex-e2e-XXXX/haruspex ./cmd/haruspex` in `api/`.
4. **Postgres**, unchanged: `tests/globalSetup.ts` `setup()` (container,
   every migration through the same kysely migrator the old harness used,
   role `app_user`). The owner URL is written to
   `e2e/.state/owner-database-url.txt` for `e2e/support/db.ts`.
5. **Stub IdP** (`e2e/support/idp-stub.ts`) on the IdP port.
6. As the owner: delete the `00000000_bootstrap` row from `kysely_migration`
   (the server's start-up check, `api/internal/schema`, must see exactly
   `migrations/`), then **seed** (`e2e/support/seed.ts`), write `seed.json`,
   mint the readiness token and the wrong-audience token.
7. **The server**: the binary as a child in its own process group, cwd the
   repository root, output to `test-results/app.log`. Environment, exactly:
   inherited `PATH HOME TMPDIR USER LANG TZ`; `NODE_ENV=production`;
   `DATABASE_URL` (as `app_user`, so row-level security applies);
   `IDP_BASE_URL` = `IDP_PUBLIC_URL` = the stub; `IDP_AUDIENCE=ethanswan:haruspex`;
   `IDP_CLIENT_ID` / `IDP_CLIENT_SECRET` = `e2e`; `JWT_SECRET=e2e`;
   `APP_BASE_URL=http://localhost:<port>`; `MCP_RESOURCE_URL=<app>/mcp`;
   `WEB_DIST=<repo>/web/dist`; `SENTRY_ENABLED=false` (and no `SENTRY_DSN`);
   `LOG_LEVEL=info`; `PORT`; `HOST=127.0.0.1`. No `PUBSUB_TOPIC` or
   `GCP_PROJECT_ID`: a notification fails at publish, is logged, and the
   operation that caused it carries on (the create-props check relies on it).
8. **Readiness** (60 s, every 250 ms): `GET /api/health` 200, then
   `GET /api/v1/me` with the minted reader token answers that run's reader
   (id, `idp_user_id`, email); a different user fails at once; then nothing
   may answer on [::1]:port and the child must still be alive. On failure it
   prints what readiness last saw, the listeners, and the tail of the log.
9. **Sessions**: every user in `SESSION_USERS` (`e2e/support/harness.ts`) is
   registered with the stub and signed in through the real flow by
   `e2e/support/sign-in.ts`, over plain HTTP: `/oauth/login` → the stub's
   `/oauth/authorize` → `/oauth/callback` (which trades the code with its
   PKCE verifier, validates the token against the stub's JWKS and syncs the
   user from userinfo). The cookies the callback set (`token`,
   `refresh_token`, with their attributes) become
   `e2e/.state/<user>.json`, and `/api/v1/me` must then name that user. There
   is no app-side bypass anywhere.

Teardown (`e2e/global-teardown.ts`): stop the server (SIGTERM to its group,
SIGKILL after 10 s) and remove its binary directory; stop the stub; stop
Postgres. Each step runs even if an earlier one failed, and it runs after a
global setup that threw (checked by pointing `E2E_SERVER_BINARY` at
`/usr/bin/false`: the log tail printed, everything was stopped).

### The stub IdP

Held to what the Go server demands (`notes/auth.md`): ES256 tokens (`kid`
`e2e`, `typ` `at+jwt`), `iss` = its own URL = `IDP_PUBLIC_URL` exactly, `aud`
an array containing `ethanswan:haruspex`, `exp`, `sub`, plus `email`,
`username`, `client_id`, `scope`, `jti` as identity sends them; JWKS at
`/.well-known/jwks.json`.

- `GET /oauth/authorize`: checks client, registered redirect URI and an S256
  challenge (400 text otherwise). Who it signs in is the stub's stand-in for
  identity's own session: the cookie `e2e_sign_in_as=<sub>` on the stub's
  origin names a registered user; without it, the newcomer (a fresh random
  `sub` each run). The cookie `e2e_token_ttl=<seconds>` shortens the next
  sign-in's access token. Appends `iss`, as identity does.
- `POST /oauth/token`: `client_secret_post` only (401 `invalid_client`).
  `authorization_code`: single use; `invalid_grant` for an unknown code, a
  redirect mismatch, a missing verifier or a wrong one. **`refresh_token`
  (new):** single use, rotated on every use (a spent one is `invalid_grant`);
  refreshed tokens last an hour. Anything else `unsupported_grant_type`.
- `GET /oauth/userinfo`: the registered profile behind a token it issued
  (`given_name`/`family_name` from the seeded name, so the callback's sync
  leaves names alone).
- `GET /_stub/token-requests`: what the token endpoint was asked, with the
  PKCE verdict and outcome.

### The fixture (`e2e/support/fixtures.ts`)

Every spec imports `test` and `expect` from here. After each test it fails
on: an uncaught page error; any 5xx; **any failed `/api/v1` request (4xx, or
no answer other than a navigation's abort) the spec did not declare first
with `apiErrors.allow({ method, path, status })`**; and any request to a host
other than the app and the stub (also aborted). `pageAs(user)` opens a page
in a second browser context signed in as another session user, under the
same checks.

`e2e/support/db.ts` (`ownerQuery`) is for the two things a browser cannot
do: move time (a deadline passes, a prop is settled, while a page is open)
and prove a page wrote nothing.

## Specs and what they cover

Ported (same assertions; selectors unchanged except where noted):

| Spec | Checks |
|---|---|
| `health` | `GET /api/health` 200 |
| `signed-out` | landing page in place at `/`; `/login` sheet; `/account` → `/login?redirect=…`; `/oauth/login` → stub with an S256 challenge; `/help` public; SURPRISE wrong-audience (**fixme, F1**); new: a wrong-audience token is refused (`/api/v1/me` is anonymous, `/account` goes to sign in, `/` is the landing page) |
| `sign-in` | the newcomer signs in in a real browser through the stub; created and named from userinfo; navigation passes authorize then callback; exactly one verified code exchange **during this sign-in** (it now counts from before the sign-in, since global setup makes seven of its own); the stub refuses a wrong verifier |
| `reader` | dashboard, overview links, open/resolved lists, forecast 70% survives a reload, standings, account, help, `/admin` "No access" |
| `admin` | admin index, users list, resolve true |
| `routes` | **reads `web/src/routes/route-table.tsx`** (every `path: "…"`; patterns like `/competitions/:competitionId`), and fails when a route there is not in `SWEEP`, `COVERED` or `SKIPPED`, or a listed route is gone; then renders each swept route |

New, one spec per write flow, each asserting the visible result and that it
survives a reload:

| Spec | Flow |
|---|---|
| `forecast-binary` | forecast a binary prop (POST), change it (PATCH); one forecaster throughout |
| `forecast-choice` | a one_of forecast (60/30/10) and an any_of forecast (90/15/50) |
| `create-props` | as a private competition's admin (not a site admin): a binary, a one_of (3 options) and an any_of (2 options) prop, with notes and both deadlines; found in the open list; kind, options, deadlines on the prop page. The binary one leaves "Email the members" on, so a failed publish is shown not to break creation |
| `edit-prop` | a site admin edits claim and notes |
| `resolve-props` | resolve true; resolve a one_of with its winner; void; unresolve (reopens and takes forecasts) |
| `forecast-refusals` | deadline passes while the page is open → "Cannot create forecasts past the due date"; prop resolved while open → "This prop has been resolved; forecasts are closed"; no forecast row either time |
| `competition-members` | site admin creates a private competition (creator is its admin), adds a member as forecaster, promotes them, removes them |
| `create-competition` | site admin creates a public competition with open, due and end dates (shown in UTC) |
| `personal-props` | with the flag: create a personal prop with deadlines; without it: `/props` and `/props/new` show "Not available" and the navbar offers no way in |
| `suggest-prop` | reader suggests; admin sees it, accepts, follows "Create a prop now?" to the new-prop form filled with claim and notes; the acceptance persisted |
| `feature-flags` | admin turns personal-props on for one forecaster, who then gets `/props` |
| `notification-preferences` | turn announcements off on `/account` |
| `deactivate-user` | admin deactivates a user; that user's still-valid cookie is refused (sign-in page, `/api/v1/me` anonymous); reactivated, it works again |
| `impersonation` | start (banner, `/account` is the target, `/admin` refuses the target), across a reload; stop (back to `/admin/users`, admin again) |
| `unsubscribe` | a signed link (format of integrations.md §5, signed with the harness's `JWT_SECRET`) opened with no session asks and writes nothing (no `notification_preferences` row; the account page still says on); pressing "Turn it off" writes `enabled = false`, survives a reload, and the account page agrees |
| `sign-out` | user menu → Log out → `/login`; `token` and `refresh_token` cookies gone, and a planted `token=x` stays anonymous; signed out across a reload and on `/account`, `/`, `/api/v1/me`. The strict "nothing that needs a session is sent" variant was fixme (F2) until the fix |
| `token-refresh` | (not a write flow; the stub's refresh grant made it possible) a real sign-in with a 30 s token; the account page's burst of requests leads to exactly one refresh at the stub (DECISIONS.md 34) and an hour-long cookie; still signed in after a reload |
| `stale-bundle` | the help page's chunk answered 404 once on a client-side navigation → one reload, Help renders; answered 404 every time → one reload only, then the "Something went wrong" sheet |

Seed (`e2e/support/seed.ts`): the old rows unchanged, plus separate rows per
spec so no check depends on another's writes: users `deactivatable`,
`flagless`, `flagTarget`, `unsubscriber`, `impersonationTarget` (each with a
session) and `memberCandidate`; `forecastCompetition` with a binary, a one_of
and an any_of prop; `adminCompetition` with the props to edit, resolve true,
resolve with a winner, void and unresolve; private `refusalCompetition`
(reader a forecaster) with the deadline and settled props; private
`readerAdminCompetition` (reader its admin).

## Findings

**F1. SURPRISE: a wrong-audience token renders `/account` as "You are not
signed in." in place.** Spec `signed-out.e2e.ts`, the SURPRISE test, ported
with its name and assertion and marked `fixme`. Old app: the proxy only
checked the cookie existed and had not expired, so `/account` rendered and
the page itself said "You are not signed in." with a "Sign in" link. New app:
the server refuses the token (wrong audience), `/api/v1/me` is anonymous, and
the access guard redirects to `/login?redirect=%2Faccount`. **Deliberate:**
DECISIONS.md 31 ("The 'Not signed in' sheets some pages had are gone,
because the access guard sends a signed-out reader to the login page
first"), with 35 (the server never redirects; the frontend does). The
security property the SURPRISE guarded (the token is refused) is checked by
the new test beside it.

**F2 was fixed on 2026-11-29** (the strict sign-out test is a real test now,
and the suite is 129 passed, 1 skipped). What follows is the finding as
first written.

**F2. Signing out sends one request the server refuses.** Spec
`sign-out.e2e.ts`, "signing out makes no request the server refuses",
marked `fixme`; the main sign-out test declares the 401 with
`apiErrors.allow` and points here. Old app: after `logout`, the SWR
revalidation of the flag route met the proxy's redirect and the hook read
"off"; nothing was refused. New app: during sign-out the frontend sends
`GET /api/v1/me/feature-flags/personal-props` without a session and gets
401. Cause, as far as I can tell: `resetSession` (`web/src/api/query-client.ts`)
refetches `me` (now anonymous) and then resets every other query, which
refetches the navbar's `useFeatureFlag("personal-props")` before React has
re-rendered it with `enabled: false`. Harmless on screen (the flag reads
off), but it is the kind of mismatch the fixture exists to catch. **Looks
like a small bug in the new frontend**, not recorded in DECISIONS.md. A fix
would be to remove (rather than reset) the session-scoped queries, or to
cancel and reset before refetching `me`.

Not findings, checked: a public competition's prop page says "Forecasts due —"
(the old sheet reads the prop's own date too); a resolved prop says "You did
not forecast this one before the deadline." (same copy as the old sheet); a
deactivated user's session goes to the sign-in page (F1's decision; the old
suite had no check of it).

## When the Next app and `tests/helpers` are deleted

The harness still imports these from the old app. Move them (or their
replacements) somewhere permanent first, for example `e2e/support/` or the
`db/` directory DESIGN.md proposes:

| Old file | Used by | For |
|---|---|---|
| `tests/globalSetup.ts` | `e2e/global-setup.ts` (`setup`), `e2e/global-teardown.ts` (`teardown`) | the Postgres container, migrating it, the `app_user` role, `TEST_DATABASE_URL` / `TEST_RLS_DATABASE_URL` |
| `tests/helpers/migrator.ts` | `tests/globalSetup.ts` | the kysely migrator: `00000000_bootstrap` then `migrations/` (read from `process.cwd()/migrations`, so the suite must run from the repository root) |
| `tests/helpers/000000000000_create-initial-schema.ts` | `tests/helpers/migrator.ts` | the bootstrap schema migrated on top of |
| `tests/helpers/testFactories.ts` | `e2e/support/seed.ts` (`TestDataFactory`, types `TestCompetition`, `TestProp`, `TestUser`) | seeding |
| `tests/helpers/testIdTracker.ts` | `tests/helpers/testFactories.ts` | imports `vitest` at run time (`TestRunner.getCurrentTest`); `seed.ts` replaces the factory's `getTracker()` so the tracker is never used, but the module still loads, so `vitest` must stay installed until the factory is moved without it |
| `types/db_types.ts` (as `@/types/db_types`) | `e2e/global-setup.ts`, `e2e/support/seed.ts` (types only: `Database`, `PropOption`); also `tests/globalSetup.ts` and `tests/helpers/testFactories.ts` | Kysely's table types. Used only as types, erased when Playwright compiles, but the root `tsconfig.json`'s `@/*` path must resolve for typechecking |
| `migrations/` | `tests/helpers/migrator.ts` | the real schema (already listed in CUTOVER.md §6 as kept) |

Root `package.json` dependencies the harness needs: `@playwright/test`,
`playwright`, `@testcontainers/postgresql`, `kysely`, `pg`, `jose`, and (via
the tracker) `vitest`. The root `tsconfig.json` compiles `e2e/` and gives it
the `@/` alias; keep an equivalent when the root is trimmed. Nothing in
`e2e/` imports from `app/`, `components/`, `lib/` or the Next build any more.

## Not done

- `/mcp` has no browser check (it had none before either). Another task was
  rebuilding `api/internal/mcp` at the time; the server's environment already
  sets `MCP_RESOURCE_URL`, so a metadata check is a few lines when wanted.
- CUTOVER.md "Not done yet" items 4 (stale chunks) and 6 (suite not
  retargeted; no bind address) are now done, but that file is not mine to
  edit.
- The repository's `CLAUDE.md` still describes `npm run test:e2e` as needing
  `npm run build` at the root; it no longer does (global setup builds `web/`
  and `api/`). Not my file.
- (Done since: `.github/workflows/pr-checks.yml` runs this suite in its
  Smoke job.) As first written: CI did not run this suite against the
  new stack yet; it needs Go, `npm ci` in `web/`, and either nothing more
  (global setup builds both) or `E2E_WEB_BUILD=never` plus
  `E2E_SERVER_BINARY` after its own build steps.
