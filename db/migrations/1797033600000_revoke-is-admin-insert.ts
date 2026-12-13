import type { Kysely } from "kysely";
import { sql } from "kysely";

// Takes from app_user, the role the server connects as, the last way it had
// to write users.is_admin: INSERT (is_admin), which the sign-up INSERT needed
// while it named the column with a literal false. It no longer does (#373),
// and that image is what staging and prod ran before this migration, so the
// pods still serving while it runs are not affected. With it gone, no SQL the
// server can be made to run creates a site admin; that is done by hand, as
// the owner.
export async function up(db: Kysely<any>): Promise<void> {
  // Sign-up now relies on this default, so state it rather than trust that
  // every database has it: without one a sign-up fails, and with a default of
  // true it would make an admin. The baseline schema came from dumps, not from
  // a migration. Setting what is already set changes nothing.
  await sql`ALTER TABLE users ALTER COLUMN is_admin SET DEFAULT false`.execute(db);

  const role = await sql`SELECT FROM pg_roles WHERE rolname = 'app_user'`.execute(db);
  if (role.rows.length === 0) {
    console.warn("WARNING: app_user does not exist, so there is nothing to revoke from it.");
    return;
  }
  await sql`REVOKE INSERT (is_admin) ON users FROM app_user`.execute(db);

  // As Postgres will decide it, counting PUBLIC and inherited memberships.
  const held = await sql<{ held: boolean }>`
    SELECT has_column_privilege('app_user', 'users', 'is_admin', 'INSERT, UPDATE') AS held
  `.execute(db);
  if (held.rows[0].held) {
    throw new Error(
      "app_user can still write users.is_admin some other way " +
        "(a table-wide grant, one to PUBLIC, or membership of another role)",
    );
  }
}

// The previous image's SQL works without the grant, so going back needs
// nothing. The default stays.
export async function down(): Promise<void> {}
