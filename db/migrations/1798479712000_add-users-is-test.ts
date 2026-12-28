import type { Kysely } from "kysely";
import { sql } from "kysely";

// Marks an account as a test account: one a site admin made to try things
// with, not a person. Forecast progress, the Stats page and announcements
// leave these out; everything else (standings, rosters, what the account
// itself can do) treats them like any other. Set by a site admin only.

export async function up(db: Kysely<any>): Promise<void> {
  await sql`ALTER TABLE users ADD COLUMN is_test boolean NOT NULL DEFAULT false`.execute(db);

  // CREATE OR REPLACE may only add columns at the end, which leaves
  // v_suggested_props, which reads this view, and the view's grant alone. It
  // resets the options it does not name, so they are repeated.
  await sql`
    CREATE OR REPLACE VIEW v_users WITH (security_barrier = true, security_invoker = true) AS
    SELECT id, name, email, is_admin, deactivated_at, created_at, updated_at,
      idp_user_id, username, picture_url, is_test
    FROM users
  `.execute(db);

  // UPDATE alone: sign-up does not name the column, so it takes the default.
  await sql`
    DO $$ BEGIN
      IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'app_user') THEN
        GRANT UPDATE (is_test) ON users TO app_user;
      END IF;
    END $$
  `.execute(db);
}

export async function down(db: Kysely<any>): Promise<void> {
  // A view cannot lose a column in place, and v_suggested_props reads this
  // one, so both are rebuilt, with the grants the least-privilege migration
  // gave them.
  await sql`DROP VIEW v_suggested_props`.execute(db);
  await sql`DROP VIEW v_users`.execute(db);
  await sql`ALTER TABLE users DROP COLUMN is_test`.execute(db);
  await sql`
    CREATE VIEW v_users WITH (security_barrier = true, security_invoker = true) AS
    SELECT id, name, email, is_admin, deactivated_at, created_at, updated_at,
      idp_user_id, username, picture_url
    FROM users
  `.execute(db);
  await sql`
    CREATE VIEW v_suggested_props WITH (security_barrier = true, security_invoker = true) AS
    SELECT suggested_props.id, suggested_props.prop AS prop_text, suggested_props.notes,
      suggested_props.created_at, suggested_props.suggester_user_id AS user_id,
      v_users.name AS user_name, v_users.email AS user_email, suggested_props.status,
      suggested_props.decided_at, decider.name AS decided_by_name
    FROM suggested_props
    JOIN v_users ON suggested_props.suggester_user_id = v_users.id
    LEFT JOIN v_users AS decider ON suggested_props.decided_by = decider.id
  `.execute(db);
  await sql`
    DO $$ BEGIN
      IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'app_user') THEN
        GRANT SELECT ON v_users, v_suggested_props TO app_user;
      END IF;
    END $$
  `.execute(db);
}
