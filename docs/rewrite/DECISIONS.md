# Decisions made during the rewrite

Written as they are made, for the owner to read afterwards. Each entry says
what was decided, why, and what it costs if it turns out wrong. Entries marked
**YOURS TO CONFIRM** are the ones worth discussing.

## Standing instructions from the owner (2026-11-28)

- Go backend, standalone lightweight frontend, both in this repository.
- Reimplement everything, with the existing app as the spec.
- Compatibility may be broken where it is purely an inconvenience.
- A hard cutover on 2026-11-29 or 11-30; both versions supported only briefly.
- Layout and setup are Claude's call.
- The owner was asleep while most of this was built; nothing was merged,
  promoted or deployed without him.

## Decisions

1. **Everything happens on the branch `go-rewrite`.** Nothing reaches `main`,
   so staging and production keep running the current app until the owner
   merges the cutover. *If wrong:* nothing; it is a branch.

2. **Layout: `api/` (Go module) and `web/` (the frontend), beside the old app.**
   The old Next app stays at the repository root until the cutover commit
   deletes it, so the old tests keep running as the reference while the new
   code is written. *If wrong:* a rename.

3. **Go libraries.** Standard-library `net/http` routing; `pgx` for Postgres;
   `goose` for migrations; `go-oidc` and `oauth2` for sign-in (the pattern
   bifrost uses); the official MCP Go SDK (v1.8.0); Google's Pub/Sub client;
   `sentry-go`; Testcontainers for database tests. Versions are pinned in
   `api/go.mod`. *If wrong:* each is behind an internal package and
   replaceable.
