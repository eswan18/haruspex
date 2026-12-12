-- Creates app_user, the role the server connects as. Run by hand, once per
-- database, as the database owner, BEFORE the migrations run there.
--
-- This is all of it. What app_user may do is decided by the migrations
-- (db/migrations/1796860800000_least-privilege-app-user.ts and, after it,
-- each table's own migration), which grant only when the role exists. Grant
-- nothing here: anything granted by hand is either redundant or a privilege
-- the repository does not know about.
--
-- If the role is created on a database the migrations have ALREADY run on,
-- those grants were skipped (the migration logs a warning). Replay them from
-- the snapshot of what the migrations grant, as local-pg-container.yaml does:
--
--   grep -E '^GRANT .* TO app_user;$' api/internal/testdb/schema.sql | psql "$OWNER_URL"

CREATE ROLE app_user WITH LOGIN PASSWORD '<redacted>';
