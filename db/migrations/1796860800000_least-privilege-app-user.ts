import type { Kysely } from "kysely";
import { sql } from "kysely";

// Gives app_user, the role the server connects as, exactly the privileges the
// server's SQL needs and nothing else, and stops new tables being granted to
// it implicitly.
//
// Before this, app_user held SELECT, INSERT, UPDATE and DELETE on every table
// (db/sql_scripts/create_app_user.sql, run by hand), plus default privileges
// that gave the same on every future table. So it could write users.is_admin
// on the bare pool (users has no row-level security), write kysely_migration,
// and re-point a forecast's prop_id, which update_own_forecasts does not look
// at. From here on the migrations are the only place app_user's privileges
// are written, and a new table needs an explicit GRANT in its own migration.
//
// Written to run on a database nobody can inspect first (staging, prod, every
// preview branch):
//
//   - It assumes nothing about what app_user holds now: it revokes everything
//     it can see app_user holding, then grants the list below. Running it
//     again gives the same result.
//   - It never names a sequence: each table's sequences are found from its
//     column defaults, so a baseline table whose sequence is named otherwise
//     still gets the right one.
//   - It touches only objects the migrating role owns (or can act for). It
//     refuses, before changing anything, if a table in the list is missing or
//     belongs to someone else, and only warns about other people's objects
//     in the schema that app_user holds something on.
//   - It ends by checking, with has_table_privilege and has_column_privilege
//     (which count PUBLIC and inherited role memberships, unlike the ACLs it
//     edits), that the refusals this migration exists for really hold. If
//     app_user still could write is_admin through some route this migration
//     cannot see, it fails: the batch rolls back, the new pod waits in Init,
//     and the old pods keep serving.
//
// Locks: GRANT and REVOKE rewrite a pg_class (or pg_attribute) row and send a
// cache invalidation; they take no lock on the table that conflicts with
// SELECT, INSERT, UPDATE or DELETE, so they do not queue behind the app's
// queries or block them, and the 5-second lock_timeout is not a concern.
// Until this transaction commits, other sessions keep the old privileges;
// afterwards, the next statement each session runs is checked against the
// new ones.
//
// Rolling deploys: the previous image keeps serving while this runs and
// after. Every statement in that image is allowed by the list below; in
// particular users keeps INSERT on is_admin, because the sign-up INSERT
// (api/internal/auth/userstore_pg.go) names the column with a literal false.
//
// app_user must exist before this runs (db/sql_scripts/create_app_user.sql).
// If it does not, nothing is granted and a warning says so.

/** What app_user may do with one relation in schema public. */
interface Grant {
  /** Table or view name in schema public. */
  relation: string;
  /** Table-wide privileges. */
  table: readonly ("SELECT" | "INSERT" | "DELETE")[];
  /** Columns INSERT may name, when it is not table-wide. */
  insert?: readonly string[];
  /** Columns UPDATE may set. Never table-wide. */
  update?: readonly string[];
}

// One row per relation the server reads or writes, from the SQL in
// api/internal/{store,auth,notify,schema}. Anything not here gets nothing.
// kysely_migration_lock is deliberately absent.
const GRANTS: readonly Grant[] = [
  { relation: "benchmark_forecasts", table: ["SELECT", "INSERT"],
    update: ["forecast", "notes", "updated_by", "updated_at"] },
  { relation: "benchmark_probabilities", table: ["SELECT", "INSERT"], update: ["probability"] },
  // UPDATE on name and description also covers SELECT ... FOR UPDATE.
  { relation: "benchmarks", table: ["SELECT", "INSERT"], update: ["name", "description"] },
  { relation: "browser_refresh_claims", table: ["SELECT", "INSERT", "DELETE"],
    update: ["owner", "expires_at", "result"] },
  { relation: "categories", table: ["SELECT"] },
  { relation: "competition_members", table: ["SELECT", "INSERT", "DELETE"], update: ["role", "updated_at"] },
  { relation: "competitions", table: ["SELECT", "INSERT", "DELETE"],
    update: ["name", "forecasts_open_date", "forecasts_close_date", "end_date"] },
  { relation: "feature_flags", table: ["SELECT", "INSERT"], update: ["enabled"] },
  { relation: "forecast_options", table: ["SELECT", "INSERT", "DELETE"] },
  // Not prop_id or user_id: a forecast stays on its prop and with its owner.
  { relation: "forecasts", table: ["SELECT", "INSERT"], update: ["forecast"] },
  // Read by the server's startup check; written only by migrations.
  { relation: "kysely_migration", table: ["SELECT"] },
  { relation: "notification_preferences", table: ["SELECT", "INSERT"], update: ["enabled", "updated_at"] },
  { relation: "prop_options", table: ["SELECT", "INSERT"], update: ["text"] },
  { relation: "props", table: ["SELECT", "INSERT", "DELETE"],
    update: ["text", "notes", "category_id", "competition_id", "forecasts_due_date", "resolution_due_date"] },
  { relation: "resolution_options", table: ["SELECT", "INSERT", "DELETE"] },
  { relation: "resolutions", table: ["SELECT", "INSERT", "DELETE"],
    update: ["resolution", "voided", "notes", "user_id"] },
  { relation: "suggested_props", table: ["SELECT", "INSERT"], update: ["status", "decided_by", "decided_at"] },
  { relation: "user_active_days", table: ["SELECT", "INSERT"] },
  // No DELETE, and nothing can set is_admin after the row exists. INSERT is
  // per column so that is_admin can be taken out of it on its own later, once
  // no running image names it.
  { relation: "users", table: ["SELECT"],
    insert: ["name", "email", "is_admin", "idp_user_id", "username", "picture_url"],
    update: ["name", "email", "username", "picture_url", "deactivated_at"] },
  { relation: "v_benchmark_forecasts", table: ["SELECT"] },
  { relation: "v_competition_members", table: ["SELECT"] },
  { relation: "v_feature_flags", table: ["SELECT"] },
  { relation: "v_forecasts", table: ["SELECT"] },
  { relation: "v_prop_options", table: ["SELECT"] },
  { relation: "v_props", table: ["SELECT"] },
  { relation: "v_suggested_props", table: ["SELECT"] },
  { relation: "v_users", table: ["SELECT"] },
];

const ident = (name: string) => sql.id(name);
const qualified = (name: string) => sql.id("public", name);
const columns = (names: readonly string[]) => sql.join(names.map(ident));

export async function up(db: Kysely<any>): Promise<void> {
  const role = await sql<{ oid: number }>`SELECT oid FROM pg_roles WHERE rolname = 'app_user'`.execute(db);
  if (role.rows.length === 0) {
    console.warn(
      "WARNING: role app_user does not exist, so it was granted nothing. Create it " +
        "(db/sql_scripts/create_app_user.sql) and grant it what the migrations would " +
        "have (the GRANT lines of api/internal/testdb/schema.sql).",
    );
    return;
  }

  // Refuse before changing anything if a listed relation is missing or is
  // not ours to grant on (USAGE: we must hold the owner's privileges, not
  // merely be able to SET ROLE to it).
  const names = GRANTS.map((g) => g.relation);
  const notOurs = await sql<{ relation: string }>`
    SELECT n.relation FROM unnest(${names}::text[]) AS n(relation)
    LEFT JOIN pg_class c ON c.oid = to_regclass('public.' || quote_ident(n.relation))
    WHERE c.oid IS NULL OR NOT pg_has_role(c.relowner, 'USAGE')
  `.execute(db);
  if (notOurs.rows.length > 0) {
    throw new Error(
      "Cannot set app_user's privileges: these relations are missing from schema public, or " +
        "the migrating role does not own them: " +
        notOurs.rows.map((r) => r.relation).join(", "),
    );
  }

  // 1. Take away everything app_user holds on what we own in public: every
  //    table, view and sequence, column privileges with them (REVOKE on a
  //    table revokes its column privileges too). CASCADE in case app_user
  //    ever passed a privilege on.
  const ours = await sql<{ name: string; is_sequence: boolean }>`
    SELECT c.relname AS name, c.relkind = 'S' AS is_sequence
    FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
      AND pg_has_role(c.relowner, 'USAGE')
    ORDER BY c.relname
  `.execute(db);
  for (const { name, is_sequence } of ours.rows) {
    await (is_sequence
      ? sql`REVOKE ALL ON SEQUENCE ${qualified(name)} FROM app_user CASCADE`
      : sql`REVOKE ALL ON TABLE ${qualified(name)} FROM app_user CASCADE`
    ).execute(db);
  }
  const theirs = await sql<{ name: string }>`
    SELECT c.relname AS name
    FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p', 'v', 'm', 'f', 'S')
      AND NOT pg_has_role(c.relowner, 'USAGE')
      AND (EXISTS (SELECT FROM aclexplode(c.relacl) a WHERE a.grantee = ${role.rows[0].oid})
        OR EXISTS (SELECT FROM pg_attribute att, aclexplode(att.attacl) a
                   WHERE att.attrelid = c.oid AND a.grantee = ${role.rows[0].oid}))
  `.execute(db);
  for (const { name } of theirs.rows) {
    console.warn(`WARNING: app_user holds privileges on public.${name}, which the migrating role does not own; left as they are.`);
  }

  // 2. Grant exactly the list.
  await sql`GRANT USAGE ON SCHEMA public TO app_user`.execute(db);
  for (const g of GRANTS) {
    const rel = qualified(g.relation);
    await sql`GRANT ${sql.raw(g.table.join(", "))} ON TABLE ${rel} TO app_user`.execute(db);
    if (g.insert) {
      await sql`GRANT INSERT (${columns(g.insert)}) ON TABLE ${rel} TO app_user`.execute(db);
    }
    if (g.update) {
      await sql`GRANT UPDATE (${columns(g.update)}) ON TABLE ${rel} TO app_user`.execute(db);
    }
    // A serial column's default calls nextval, which needs USAGE on the
    // sequence. Found through the default's dependency rather than by name.
    // (An identity column needs no sequence privilege; it has no default.)
    if (g.table.includes("INSERT") || g.insert) {
      const sequences = await sql<{ name: string }>`
        SELECT DISTINCT s.relname AS name
        FROM pg_attrdef ad
        JOIN pg_depend d ON d.classid = 'pg_attrdef'::regclass AND d.objid = ad.oid
          AND d.refclassid = 'pg_class'::regclass
        JOIN pg_class s ON s.oid = d.refobjid AND s.relkind = 'S'
        JOIN pg_namespace n ON n.oid = s.relnamespace AND n.nspname = 'public'
        WHERE ad.adrelid = ${`public.${g.relation}`}::regclass
          AND pg_has_role(s.relowner, 'USAGE')
      `.execute(db);
      for (const { name } of sequences.rows) {
        await sql`GRANT USAGE ON SEQUENCE ${qualified(name)} TO app_user`.execute(db);
      }
    }
  }

  // 3. Nothing implicit for the future. ALTER DEFAULT PRIVILEGES with no FOR
  //    ROLE changes the defaults of the role running it, which is the
  //    migrating role, the one that creates every table: so a table a later
  //    migration creates and forgets to grant is invisible to app_user, and
  //    the Go suite (which runs as app_user) fails rather than passing by
  //    accident. Both the schema-wide and global forms, since the old script
  //    used the schema form and either may exist. Defaults that another role
  //    set for its own objects are cleared too when we can act for it.
  for (const kind of [sql`TABLES`, sql`SEQUENCES`]) {
    await sql`ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON ${kind} FROM app_user`.execute(db);
    await sql`ALTER DEFAULT PRIVILEGES REVOKE ALL ON ${kind} FROM app_user`.execute(db);
  }
  const defaults = await sql<{ owner: string; schema: string | null; is_sequence: boolean; ours: boolean }>`
    SELECT DISTINCT pg_get_userbyid(d.defaclrole) AS owner, n.nspname AS schema,
      d.defaclobjtype = 'S' AS is_sequence, pg_has_role(d.defaclrole, 'MEMBER') AS ours
    FROM pg_default_acl d
    LEFT JOIN pg_namespace n ON n.oid = d.defaclnamespace
    CROSS JOIN LATERAL aclexplode(d.defaclacl) a
    WHERE a.grantee = ${role.rows[0].oid} AND d.defaclobjtype IN ('r', 'S')
  `.execute(db);
  for (const { owner, schema, is_sequence, ours } of defaults.rows) {
    if (!ours) {
      console.warn(`WARNING: default privileges of role ${owner} still grant app_user on new ${is_sequence ? "sequences" : "tables"}; the migrating role cannot change them.`);
      continue;
    }
    await sql`ALTER DEFAULT PRIVILEGES FOR ROLE ${ident(owner)} ${schema === null ? sql`` : sql`IN SCHEMA ${ident(schema)}`} REVOKE ALL ON ${is_sequence ? sql`SEQUENCES` : sql`TABLES`} FROM app_user`.execute(db);
  }

  // 4. Check the refusals this exists for, as Postgres will decide them:
  //    these functions count PUBLIC and inherited memberships too.
  const leaks = await sql<{ leak: string }>`
    SELECT leak FROM (VALUES
      ('UPDATE users.is_admin', has_column_privilege('app_user', 'public.users', 'is_admin', 'UPDATE')),
      ('DELETE or TRUNCATE users', has_table_privilege('app_user', 'public.users', 'DELETE, TRUNCATE')),
      ('write kysely_migration', has_table_privilege('app_user', 'public.kysely_migration', 'INSERT, UPDATE, DELETE, TRUNCATE')),
      ('use kysely_migration_lock', to_regclass('public.kysely_migration_lock') IS NOT NULL
        AND has_table_privilege('app_user', 'public.kysely_migration_lock', 'SELECT, INSERT, UPDATE, DELETE, TRUNCATE')),
      ('UPDATE forecasts.prop_id or user_id', has_column_privilege('app_user', 'public.forecasts', 'prop_id', 'UPDATE')
        OR has_column_privilege('app_user', 'public.forecasts', 'user_id', 'UPDATE'))
    ) AS checks(leak, held)
    WHERE held
  `.execute(db);
  if (leaks.rows.length > 0) {
    throw new Error(
      "app_user still holds privileges this migration revoked, so it gets them some other way " +
        "(granted to PUBLIC, or through membership of another role): " +
        leaks.rows.map((r) => r.leak).join("; "),
    );
  }
}

// Down restores no blanket grants: going back to "app_user may do anything"
// is not something to automate. It leaves the least-privilege grants alone.
export async function down(): Promise<void> {}
