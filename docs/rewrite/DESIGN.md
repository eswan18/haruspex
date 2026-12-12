# Haruspex rewrite: design

The Next.js app is replaced by a Go API and a standalone React frontend. The
existing app is the specification: `docs/rewrite/inventory/*.md` records what
it does, quirks included. This document says how the new one is built. Calls
made along the way, and the ones the owner should confirm, are in
`DECISIONS.md`.

## The rule for behaviour

**Port what the inventories record.** Where they mark something a quirk, a
"SURPRISE" or an apparent bug, the default is still to reproduce it, because a
rewrite that also "fixes" things cannot be checked against the original. Three
kinds of deviation are allowed, and each one is written into `DECISIONS.md`:

1. **Breaks the owner allowed:** sessions, URL shapes, anything that is purely
   an inconvenience.
2. **Things that only existed because of Next:** server actions, `revalidatePath`,
   the server-action encryption key, the double-encoded `redirect` parameter.
3. **Authorization that got stricter for free.** Where the old code took an
   owner field from the request (`createForecast`'s `user_id`,
   `createProp`'s `created_by_user_id`), the API takes it from the session.

Never changed: row-level security, scoring, deadlines, who may do what.

## Shape

```
api/    Go module. One binary: serves the API, MCP, sign-in and the built frontend.
web/    Vite + React + TypeScript single-page app.
db/     The existing migrations and their runner, unchanged (moved at cutover).
e2e/    The Playwright smoke suite, retargeted at the new stack.
```

One image, one Deployment, one origin. The Go binary serves:

| Path | What |
|---|---|
| `/api/v1/*` | The JSON API, for the frontend and for users' own clients |
| `/api/health` | Health, same body as today |
| `/api/unsubscribe` | The one-click unsubscribe POST, same contract as today |
| `/oauth/login`, `/oauth/callback` | Sign-in against identity (signing out is `POST /api/v1/logout`) |
| `/mcp`, `/.well-known/oauth-protected-resource/mcp` | The MCP server and its metadata |
| everything else | The frontend: static files, with `index.html` for any other path |

Same origin means no CORS, cookies that just work, and a frontend and backend
that always deploy together, so they are never out of step.

## Backend

**Layout** (`api/internal/`):

| Package | Job |
|---|---|
| `config` | Environment variables, validated at start. Same names as today. |
| `db` | The pool, and `WithRLS(ctx, userID, fn)`: a transaction whose first statement is `SELECT set_config('app.current_user_id', $1, true)` (with the transaction's time limits and JIT threshold, DECISIONS.md 74). Also `WithoutUser` for the few deliberate anonymous reads. |
| `schema` | The startup check: `kysely_migration.name` must equal the build's manifest exactly, or the process exits non-zero. |
| `auth` | Session cookies, IdP token validation (ES256, issuer, audience), refresh, impersonation, the OAuth routes. |
| `httpx` | Routing helpers, JSON in and out, the error envelope, request logging, CSRF check. |
| `rules` | Pure functions with no I/O: prop status, prop kinds, forecast validation, leaderboard, calibration, competition status, write access. Table-tested with the vectors in the inventory. |
| `store` | SQL, one file per table or view. Plain `pgx`, no code generation. |
| `ops` | The operations: one function per row of the operations inventory, taking the caller and typed input, returning typed output or an `*ops.Error`. This is the new `lib/core`; everything else is a thin caller. |
| `api` | HTTP handlers: decode, call `ops`, encode. |
| `mcp` | The MCP server and its seven tools, calling `ops` with the member view. |
| `notify` | Pub/Sub publishing, the event registry, preference filtering, unsubscribe tokens. |
| `web` | Serves the built frontend. |
| `testdb` | Test-only: starts Postgres, loads the schema snapshot, creates the non-owner role, and offers factories. |

**Errors.** `ops.Error{Code, Message, Fields}` with the five existing codes.
Messages are copied verbatim from the inventory, because users see them. On
the wire: `{"error":{"code","message","fields"}}`. Status: `VALIDATION_ERROR`
400, `NOT_FOUND` 404, `UNAUTHORIZED` 401 with no session and 403 with one,
`DATABASE_ERROR` and `UNKNOWN_ERROR` 500. Success is the bare result object.

**Sessions.** Unchanged in substance: the IdP access token in an httpOnly
`token` cookie, the refresh token in `refresh_token`. No server-side store, so
any replica can serve any request. Two things improve because the gate is now
real code and not edge middleware: every request verifies the signature,
issuer and audience (the old gate only read `exp`), and concurrent refreshes
of one token are collapsed within a process.

**Cross-site requests.** Cookies are `SameSite=Lax`. Every non-GET request to
`/api/v1` must carry `Content-Type: application/json` and a same-origin
`Origin` or `Sec-Fetch-Site`, or it is refused.

**Bearer tokens.** `/api/v1` also accepts `Authorization: Bearer`, validated
exactly as the MCP gate validates one, with the same two scopes. That is the
user-facing API. It gets the member view, as MCP does.

**Database.** The same database, schema, roles and policies. The app connects
as `app_user`; nothing connects as the owner except migrations. The migrations
and their Node runner are kept as they are for the cutover (see
`DECISIONS.md`), so the image carries a Node runtime for the `migrate`
initContainer and nothing else.

**Tests.** `rules` is unit-tested. `ops` is tested against a real Postgres
with the real schema and the non-owner role, porting the cases from the
`*.container.test.ts` and `tests/integration` files, including the "SURPRISE"
ones. The schema comes from a snapshot generated by the existing migration
tooling, so the Go tests and the old tests are checking the same database.

## Frontend

Vite, React 19, TypeScript, React Router, TanStack Query for server state,
the existing Tailwind 4 setup, Radix primitives, React Hook Form and Zod.
Components and CSS are carried over, not redrawn: the design language in
`CLAUDE.md` is unchanged.

- **Data:** one typed client in `web/src/api/`, one hook per operation.
  Mutations invalidate the queries they affect, which is what
  `revalidatePath` did.
- **Types:** generated from the Go API types by `go run ./cmd/gentypes`, and
  CI fails if they are stale. The frontend never hand-writes a response type.
- **Access:** the API is the authority. A 401 sends the reader to `/login`
  with the page they wanted; a 403 or 404 shows the same refusal screens as
  today.
- **Mocks:** MSW handlers built from the same types, used by component tests
  (Storybook was planned here and was not carried over.)
- **Email preview** stays in the browser with `marked`, as today, so its
  agreement with comms is still a JavaScript-side matter.

## Verification, in order of weight

1. Go `ops` tests against the real schema, ported from the existing tests.
2. The Playwright smoke suite, pointed at the new binary with the same stub
   IdP and seed data. It is black-box, so most of it carries over.
3. Frontend unit tests for the logic that moved to the browser.
4. A rehearsal: the branch deployed as a bifrost preview against a copy of
   staging's data, clicked through by hand.

## Cutover

1. The owner reviews `DECISIONS.md` and the rehearsal.
2. One pull request: adds `api/` and `web/`, switches the Dockerfile, the
   Kubernetes manifests, CI, the smoke suite and the factory's rules, and
   deletes the Next app.
3. Merge deploys to staging. Sign in, click through, check Sentry.
4. `bif promote haruspex`. Everyone signs in again once.
5. Rollback is `bif` rolling back to the previous image; the schema is
   untouched, so the old app runs against it unchanged.
