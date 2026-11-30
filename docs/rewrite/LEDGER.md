# Build ledger

The coordinator's record of what has been handed out and what came back. If
you are picking this up after losing context: trust this file and `git log`
over memory. Agents do not commit; the coordinator commits after each report.

## Phases

| # | Task | Directories | State |
|---|---|---|---|
| 0a | Inventories of the old app | `docs/rewrite/inventory/` | all five DONE |
| 0b | Design, decisions, conventions | `docs/rewrite/` | DONE |
| 1a | Go foundation: config, db+WithRLS, schema snapshot + testdb, startup check, ops types, httpx, web, main | `api/cmd`, `api/internal/{config,db,schema,httpx,ops,web,testdb}`, `scripts/dump-test-schema.ts` | WRITTEN, 11 database tests NEVER RUN (Docker hung). Signatures in `notes/foundation.md` |
| 1b | Pure rules in Go | `api/internal/rules` | DONE: 469 test cases |
| 1c | API contract | `docs/rewrite/API.md` | DONE: 56 endpoints, 74 types |
| 2a | Auth: token validation, session middleware, refresh, OAuth routes, impersonation, me/logout | `api/internal/auth` | after 1a |
| 2b-2f | Operations + handlers by domain (competitions/members; props/options/forecasts/resolutions; users/admin/stats/scores; suggested props/flags/prefs/categories; notify + announcements/email + unsubscribe) | `api/internal/{store,ops,api,notify}` (one file set per domain) | after 1a, 1c |
| 2g | MCP server | `api/internal/mcp` | after 2b-2f |
| 3a | Frontend scaffold: Vite, CSS and design system, router, client, auth, shell | `web/` | DONE: 205 tests; pattern in `notes/frontend-scaffold.md` |
| 3b-3e | Frontend pages by area | `web/src/...` | after 3a |
| 4a | Type generation Go -> TS, and its CI check | `api/cmd/gentypes`, `web/src/api/types.gen.ts` | after 2b-2f |
| 4b | Dockerfile, k8s, Cloud Build, preview config | root | after 2, 3 |
| 4c | Smoke suite retargeted | `e2e/` | after 4b |
| 4d | CI workflows; factory guard, sensitive rule, prompts, README for the new layout | `.github/`, docs | after 4b |
| 5 | Whole-branch review, fix wave, rehearsal notes | - | last |

## Log

- 2026-11-28 ~00:30: phases 1a, 1b, 1c dispatched.
- 2026-11-28 ~00:05: the account's usage limit stopped all four running agents
  (frontend inventory, 1a, 1b, 1c) with almost nothing written. About four and
  a half hours of the night were lost.
- 2026-11-28 04:52: limit reset; all four resumed with instructions to save
  work in stages. Usage is the binding constraint now: fan out less, and
  prefer finishing the foundation and contract over starting more.
- 2026-11-28 ~05:50: usage limit hit a second time, about an hour after the
  reset. Machine sleep also killed one agent; `caffeinate` now running.
- 2026-11-28 09:52: limit reset. API contract and frontend inventory are on
  disk and committed. Foundation (web, cmd left) and rules (nearly done)
  resumed; nothing else started, pending the owner's word on pace.
- 2026-11-28 ~10:20: rules DONE and committed. Foundation written and
  committed; its Postgres tests are unverified because OrbStack stopped
  answering. Do not start auth or the operations until
  `cd api && go test -count=1 ./internal/testdb ./internal/db ./internal/schema ./cmd/haruspex`
  passes. Frontend scaffold (3a) dispatched; it needs no Docker.
  Open point from the foundation: bearer requests must be made exempt from
  the cross-site check (decision 16) via `CrossSite.Exempt`; the server needs
  a bind-address setting for the e2e harness.
- 2026-11-28 ~11:00: frontend scaffold DONE and committed. Docker still not
  answering; the owner has been asked to restart OrbStack. Dispatched 3a2,
  the frontend data layer (all types, hooks, mocks for E1-E56; `web/src/api`,
  `web/src/mocks`), on the cheaper model. Next Docker-free work after it:
  frontend pages by area. Sentry in the browser, Storybook and the bug
  reporter are still seams.
- 2026-11-28 ~11:30: data layer (3a2) DONE and committed: 74 types, hooks
  for E1-E56, mocks, 329 tests. Dispatched 3b, reader-core pages (routes 1,
  6, 7, 8, 11, 12, 13, 15), on the cheaper model; note file
  `notes/frontend-pages-reader.md`. Remaining page batches: 3c = routes 3, 4,
  5, 9, 10, 14, 16, 17-21; 3d = admin, routes 22-31. Docker still down.
- 2026-11-28 ~10:55: 3b (reader core, routes 1, 6, 7, 8, 11, 12, 13, 15) DONE
  and committed; coordinator applied its patch to three scaffold tests; 602
  tests pass. Dispatched 3c (routes 3, 4, 5, 9, 10, 14, 16, 17-21), note file
  `notes/frontend-pages-reader2.md`. After it: 3d admin (22-31). Docker
  still down, backend still blocked.
- 2026-11-28 11:05: 3c (routes 3, 4, 5, 9, 10, 14, 16, 17-21) DONE and
  committed; 781 tests. Dispatched 3d, the admin area (22-31), note file
  `notes/frontend-pages-admin.md`. After it the frontend still needs: browser
  Sentry and the bug reporter, Storybook (optional), a pass in a real browser
  against the Go server. Docker still down; backend still blocked.
- 2026-11-28 11:20: 3d (admin, 22-31) DONE and committed. ALL 31 ROUTES
  PORTED; 962 frontend tests. Docker still hung; the coordinator's attempt to
  restart OrbStack was refused by the permission system, so that is the
  owner's to do. Dispatched 2a (auth) with database access behind an
  interface and a fake, so it is testable without Postgres; note file
  `notes/auth.md`. Other Docker-free work available after it: `notify`
  (Pub/Sub publisher behind a fake, event registry, unsubscribe tokens),
  the MCP gate, Dockerfile/k8s/CI, browser Sentry + bug reporter.
  Operations (`store`, `ops`, `api`) stay blocked until the foundation's
  database tests have run.
- 2026-11-28 ~12:10: 2a (auth) DONE and committed: 362 cases, no database
  needed; `userstore_pg.go` unverified. Signatures in `notes/auth.md`.
  Dispatched two small tasks on the cheaper model: (i) align `httpx`,
  `config` and server wiring with `API.md` §1 (unknown members ignored,
  exact generic messages, bearer exemption covers only the origin half, JSON
  envelope for mux 404/405, `IDP_AUDIENCE` required); (ii) `notify` package
  (registry, preferences, Pub/Sub publisher behind a fake, four event
  builders, unsubscribe tokens and handlers), note `notes/notify.md`.
  Still Docker-free and not yet started: the MCP server shell and gate,
  Dockerfile/k8s/Cloud Build, CI workflows, browser Sentry + bug reporter,
  the Go -> TS type generator (needs API types in Go first).
- 2026-11-28 ~12:45: `httpx`/`config`/server alignment DONE; `notify` DONE
  (pgx store unverified); two auth fixes from a security review committed.
  Wiring `notify` into `cmd/haruspex` is NOT done yet (lines are in
  `notes/notify.md`; E56 must be reachable without a session). Docker still
  down. Next Docker-free candidates: deploy files (Dockerfile, k8s, Cloud
  Build, a `db/` home for the migration runner), CI workflows, browser
  Sentry and the bug reporter.
- 2026-11-28 ~12:25: browser Sentry + bug reporter DONE and committed (988
  frontend tests). COORDINATOR STOPPED DISPATCHING HERE: everything left
  needs Postgres or Docker. When Docker answers, in order:
  1. `cd api && go test -count=1 ./...` and fix whatever the never-run
     database tests show (`db`, `testdb`, `schema`, `cmd/haruspex`,
     `auth/userstore_pg`, `notify/pgstore`).
  2. Operations by domain against `API.md` (E1-E50): `store`, `ops`, `api`.
     Wire `notify` and the session caller in. Server-side Sentry.
  3. `mcp`. 4. `cmd/gentypes` and compare with `web/src/api/types.gen.ts`.
  5. Dockerfile (with Vite Sentry variables and source maps), k8s, Cloud
     Build, preview config, a `db/` home for the migration runner.
  6. Smoke suite against the new binary. 7. CI workflows; factory guard,
     sensitive rule, prompts and README for the new layout. 8. Review pass.
- 2026-11-28 afternoon: the owner restarted OrbStack. `go test -count=1 ./...`
  PASSES IN FULL with zero skips, first run: `db.WithRLS`, `testdb` (RLS
  enforced via app_user, not via owner), the schema check, `TestServer`,
  `auth`'s pgx user store and `notify`'s pgx store are all now verified.
  Dispatched 2b: the operations pattern (`ops.Service`, `store`, `api`,
  wiring, server Sentry, `cmd/gentypes`) plus E1-E13 and E30, on the strong
  model; note file `notes/operations.md`. After it, two tasks copy the
  pattern: 2c = E14-E29 (props, options, forecasts, resolutions) and
  2d = E31-E50 (users, admin stats, suggested props, flags, preferences,
  scores, announcements, manual email).
- 2b DONE and committed (7aa2539): pattern + E1-E13, E30; 350 tests in
  ops/api/cmd, whole module green. The 17 generated types match the
  hand-written frontend types exactly. Pattern lives in
  `notes/operations.md`.
- Dispatched in parallel: 2c = E14-E29 (props, options, forecasts,
  resolutions), strong model, extends store/ops/api; and 4b = Docker image,
  Cloud Build, k8s, source maps, `docs/rewrite/CUTOVER.md`, strong model,
  touches only root deploy files and `web/vite.config.ts`.
- Queue after 2c: 2d = E31-E50 (users, admin stats, suggested props, flags,
  preferences via `*notify.Preferences` in `ops.Options`, scores,
  announcements, manual email); then `mcp`; then replace
  `web/src/api/types.gen.ts` with generator output and add the `-check` to
  CI; smoke suite; CI + factory rules; review.
- 4b DONE and committed: Dockerfile, Cloud Build, k8s, source maps,
  `docs/rewrite/CUTOVER.md` (has a 14-item "Not done yet" list; read it
  before the final review). Verified locally against a throwaway database;
  amd64, Cloud Build and the Sentry upload are unverified. The `web` test
  suite flaked 3 of 988 twice while Docker builds were running; re-run it
  on a quiet machine before trusting that.
- Server-side Sentry now sends only an allow-list of headers (review fix).
- Still to add from CUTOVER.md: a bind-address setting for the server (the
  e2e harness needs it); handle `vite:preloadError` so a page open across a
  deploy reloads instead of failing on a missing chunk.
- 2c DONE and committed (8859567): E14-E29; ops+api now 1114 tests; whole
  module green. One weak spot to re-check in review: the first ten ported
  "resolveProp against the database" cases were written from test names
  and the inventory, not from the old test bodies.
  Types: 37 of the contract's types generated so far; 4 member-level
  differences in 3 types (`PropCreate.text`, `ForecastUpdate.forecast`,
  `ResolveRequest.voided`/`outcomes`), hand-written side matches API.md;
  resolve when the generator replaces the file.
- Dispatched in parallel: 2d = E31-E50 + session type mirrors so the
  generator covers all 74 types (extends store/ops/api); and 2g = MCP
  server in `api/internal/mcp` (needs an adapter for `list_suggested_props`
  once 2d lands; see `notes/mcp.md`).
- Then: replace `types.gen.ts` from the generator; a `db/` home for
  migrations + test helpers; smoke suite on the new binary; delete the Next
  app; CI + factory rules + README/CLAUDE.md for the new layout; review.
- A security review of 2c found four issues. Dispatched a fix task limited
  to `ops/{forecasts,resolutions,props,prop_options}.go`,
  `store/{v_props,v_forecasts,sqlargs,resolutions}.go` and tests: forecast
  range validation, no forecasting on settled props, member view for bearer
  callers on all prop/forecast reads and before all prop-scoped writes. 2d
  was told to apply the member view to scores too. Three agents are now in
  the Go module at once (2d, MCP, fixes): commit carefully, by path.
- 2026-11-28 ~16:30: usage limit hit a third time; 2d, MCP and the fix task
  all stopped. On disk at that point: only scores (E46, E47) from 2d,
  nothing from MCP, partial edits from the fix task; module still built.
- 2026-11-28 18:02: limit reset. The owner asked for Opus subagents where
  sensible to save usage. Fix task RESUMED (same agent). 2d-rest and MCP
  restarted as FRESH OPUS agents with the same briefs (2d told scores exist
  and to apply the bearer member view to E46/E47). `caffeinate` renewed.
  From here on: new agents default to `model: opus`; keep the strong model
  only for security-critical work.
- Owner decisions (DECISIONS 54-55): frontend + `rules` merge unread from
  day one; ops/store/api wait for now, to be loosened later; auth/db/httpx/
  mcp gate/migrations/deploy/CI are agent-forbidden. Integration layers:
  gentypes `-check` in CI; smoke suite on the real server extended to every
  write flow; NEW: a mock-truth check (start the real server on testdb, make
  each request the frontend hooks make, compare response shape with
  `web/src/mocks` builders). Build these into phases 4c/4d.
- 2d-rest DONE and committed (1575c66): E31-E50; ALL 50 operation
  endpoints and all 74 wire types exist; whole module green.
- Bearer member view extended to competitions/members and committed
  (a8d6543); API.md updated to the code.
- MCP DONE and committed; its agent was resumed once more to wire the
  `list_suggested_props` adapter into `routes.go` itself.
- Running, both on Opus: (i) generated types replace
  `web/src/api/types.gen.ts`, generator quoting bug, `-check`, a
  wire-shape test (`notes/types.md`); (ii) smoke suite on the new stack,
  extended to every write flow, `HOST` setting, stale-bundle reload
  (`notes/smoke.md`; findings go there as `test.fixme`).
- Left: mock-truth check; a permanent home (`db/`) for migrations, runner
  and the test helpers the smoke harness imports; delete the Next app; CI;
  factory guard/tiers/prompts; README + CLAUDE.md; review pass (incl. the
  ten resolve tests ported from names, and the E33 self-deactivation
  answer in the last slice's deviation 2).
- 2026-11-28 evening: types switch committed (bf6a9ac). Running on Opus:
  smoke suite; "tidy" (decodeBody tag list, case-variant member names,
  `email` out of `UserUpdate`, frontend test flake); guard tests.
- Factory guard rewritten by the coordinator for the new layout (NOT yet
  committed; `.github/guard/{policy,sensitive,run}.ts`), tests being
  rewritten by an Opus agent told to attack the rules and report holes
  without editing them. Rulings:
  - Ruling: agent may edit `web/src` (.ts/.tsx/.css) and
    `api/internal/{rules,ops,store,api,notify}` (.go) only; `mcp` is wholly
    off-limits for now (the gate lives there; tools change rarely). Cost if
    wrong: an MCP tool issue goes to `needs-human`.
  - Ruling: `web/src/mocks/` is editable source, because the mock-truth
    check compares it with the real server. Cost if wrong: none until that
    check exists, so it MUST exist before cutover.
  - Ruling: unread = `web/src` (unless uncheckable code loading or a new
    outside host) and `api/internal/rules` (unless a non-pure import,
    TestMain, init, a compiler directive, or a skip). Everything else waits.
  - Ruling: Go module bumps never auto-merge at cutover (no go.mod
    classifier yet); npm bumps keep the minor/patch rule per directory.
    bump-fix.yml still needs teaching about `web/` and `api/`.
  - Ruling: guard tests stay in `tests/guard` on vitest; the root
    package.json survives the Next deletion as the tools package (migration
    runner, Playwright, guard tests).
  - The agent cannot run gentypes, so `make types-check` must PRINT the diff
    it wants; the repair round can then apply it. Verify this.
- 2026-11-29 owner answers: DECISIONS 5, 6, 8, 53, 60 confirmed; refusing
  duplicate body members confirmed; rules-unread and MCP-off-limits
  confirmed; ALL dependency bumps (npm and Go, any level) may merge without
  him when CI passes (replaces the minor/patch rule); Dependabot alerts and
  security updates turned ON (done via API); aim to cut over TODAY (11-29).
  Still open with him: frontend-unread vs CSP (7, 8).
- Tidy committed (796633d). Smoke committed (a9e8c74).
- CSP built (config CSP_IMG_SRC/CSP_CONNECT_SRC, web.WithPolicy, theme.js
  out of index.html, k8s configmaps). NOT committed: needs a browser run;
  add a CSP-violation failure to e2e fixtures once mock-truth agent is off
  the harness.
- Guard round 2 found build-time holes (?raw imports, Tailwind @plugin run
  code in the Docker web stage, which held SENTRY_AUTH_TOKEN). Structural
  fix: source-map upload moved to its own Dockerfile RUN using the `sentry`
  CLI (transitive dep of @sentry/vite-plugin; keep that devDependency);
  vite no longer loads the plugin. Upload is UNVERIFIED (non-fatal on
  failure). Guard patterns hardened twice; test agent on its final pass.
- Reminder for CI: must run gofmt check (packageState relies on it), go
  vet/test, web typecheck/lint/test/build, types-check, guard tests, smoke.
- 2026-11-29: branch pushed (no PR) at 86dc8e8 for the owner's preview rehearsal. ROLLBACK TAG for prod: f4e3fcb (staging and prod both on it before cutover).
- 2026-11-29 midday. Rehearsal round 1 by the owner on a preview: sign-in,
  dashboard, forecast, standings, admin, impersonation all fine. Two
  findings, both fixed and pushed (1d7fea1): navbar avatar blocked by CSP
  (staging identity data points at prod's bucket; staging now allows both),
  and "Competition not found" on a private competition after creating or
  resolving a prop (believed: pooled-host query mode made the session
  lookup fail, and a failed lookup meant "signed out"; decisions 68, 71).
  Prod's DATABASE_URL IS the pooled host (owner checked: 1).
- OWNER TO RETEST LATER TODAY on a rebuilt preview (`bif preview up
  go-rewrite`): (1) avatar shows in the navbar; (2) in a PRIVATE
  competition: create a prop, then resolve it, several times, no
  "Competition not found"; (3) no Content Security Policy errors in the
  console; (4) a quick click-through again since the Next app was deleted
  after round 1.
- Done since: Next app deleted, db/ in place (42ccbd0); README/CLAUDE.md;
  backend review fixes (exec mode, timeouts, stats for tokens); CUTOVER.md
  section 8 rewritten. Next: open the cutover PR as a draft so CI runs.
- 2026-11-29 evening. PR 294 (draft) green at 974b975: sign-out fix (F2),
  pooler test (1,407/3,000 failed in the old mode, 0 in the new), guard
  drift test now a ceiling. Waiting on the owner's retest (5 items, above
  plus: sign out from /account lands on plain /login) or his choice to
  merge and retest on staging.
- Parked for AFTER cutover: branch `db-verify-tls` (pushed, bdf0d03, no
  PR): certificate verification in Go pool and migration runner. Open its
  PR against main once 294 merges; needs a preview run; one conflict in
  CUTOVER.md item 9 (keep go-rewrite's text). Owner to check whether the
  prod secret carries `sslmode=require` (pgx: unverified).
- bifrost#91 (registry comments) to merge after 294. Fleet notes
  (`ibormeith/.claude/CLAUDE.md`) to update after 294.
