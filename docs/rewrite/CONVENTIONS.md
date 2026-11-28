# Working rules for everyone building the rewrite

Read this, then `DESIGN.md`, then the inventory sections your task names.

## Where and how

- The repository is the git worktree
  `/Users/eswan18/Develop/ibormeith/haruspex/.claude/worktrees/factory-ci`,
  branch `go-rewrite`. Work only there. Always `cd` to an absolute path.
- **Do not run git commands that change anything** (no add, commit, checkout,
  stash, reset, clean). Several people are working in this tree at once; the
  coordinator commits. `git status`, `git diff`, `git log`, `git show` are fine.
- **Stay in the directories your task gives you.** If you need something in
  someone else's package that does not exist, do not create it there: define
  a small interface on your side, say so in your report, and carry on.
- Only the foundation task edits `api/go.mod` and `api/go.sum`. Anyone else
  who needs a dependency that is not already in `go.mod` says so in their
  report and does without it.
- The old application at the repository root (`app/`, `components/`, `lib/`,
  `migrations/`, `tests/`, `e2e/`) is the reference. Read it freely. **Never
  edit it** unless your task says so.
- Nothing may contact staging, production, the real identity provider, real
  Pub/Sub or real Sentry. Tests use local containers and fakes only. Do not
  read `.env*` files or fetch secrets.
- Do not download or `go run` tools from the network. `go get`/`go mod tidy`
  (foundation only), `npm install` inside `web/` (frontend tasks only) and
  `go test` pulling the Postgres container image are fine.

## Behaviour

The existing app is the specification. `docs/rewrite/inventory/` records it:

| File | Covers |
|---|---|
| `database.md` | Tables, views, triggers, row-level security, roles, migrations |
| `operations.md` | Every server operation, the pure rules, who may do what |
| `platform.md` | Sign-in, sessions, gating, configuration, deployment, the e2e harness |
| `integrations.md` | MCP, notifications, email, unsubscribe, feature flags |
| `frontend.md` | Every page and component, forms, the design system |

Reproduce what they record, including quirks, error codes and the **exact
wording of every message a user can see**. Where an inventory and the old
code disagree, the old code wins: say so in your report. Deviate only as
`DESIGN.md` ("The rule for behaviour") allows, and list every deviation in
your report so it can go into `DECISIONS.md`. When a test in the old suite is
named "SURPRISE", port it with the same name and the same assertion.

## Go

- Go as pinned in `api/go.mod`. Standard library first; no new frameworks.
- Packages are those listed in `DESIGN.md`. `rules` imports nothing from this
  module. `ops` may import `rules`, `store`, `db`, `notify`. `api` and `mcp`
  import `ops`. Nothing imports `api`.
- Every exported function has a comment saying what it is for and anything
  surprising about it. Comments explain why, not what.
- Errors are wrapped with context (`fmt.Errorf("listing props: %w", err)`)
  and never discarded. No panics outside `main`.
- `context.Context` is the first parameter of anything that does I/O.
- SQL is written out in `store`, parameterised, never built by concatenating
  input. Sort orders come from an allow-list.
- Logging is `log/slog`. Never log tokens, cookies, secrets or email bodies.
- Tests live beside the code. Table tests for rules. Anything touching the
  database uses `testdb` and runs as the non-owner role, so row-level
  security is really in force. A test that needs Docker must skip cleanly,
  with a clear message, when Docker is not available.
- Before you report: `gofmt -l .` prints nothing for your files, `go vet`
  passes for your packages, and `go test` passes for your packages. Run them
  for **your packages only** (for example `go test ./internal/rules/...`);
  other packages may be mid-edit by someone else and are not your concern.

## Frontend

- Everything lives in `web/`. TypeScript strict. No `any` without a comment.
- Carry components over from the old app; do not redraw them. The design
  language in the root `CLAUDE.md` still applies in full.
- Server state goes through the typed client and hooks in `web/src/api/`.
  Response types come from `web/src/api/types.gen.ts`; never hand-write one.
- Before you report: `npm run typecheck`, `npm run lint` and `npm test` pass
  in `web/`.

## Your report

When you finish, reply with: what you built (files), what the tests cover and
their result, every place you deviated from the old behaviour and why, every
interface you defined because something you needed did not exist yet, and
anything you could not do or verify, stated plainly. Do not pad it.
