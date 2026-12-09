import type { Kysely } from "kysely";
import { sql } from "kysely";

// Short-lived coordination for single-use Identity grants across API replicas.
export async function up(db: Kysely<any>): Promise<void> {
  await sql`
    CREATE TABLE browser_refresh_claims (
      grant_hash bytea PRIMARY KEY,
      owner uuid NOT NULL,
      expires_at timestamptz NOT NULL,
      result bytea
    )
  `.execute(db);
  await sql`CREATE INDEX browser_refresh_expiry ON browser_refresh_claims (expires_at)`.execute(db);
}

export async function down(db: Kysely<any>): Promise<void> {
  await db.schema.dropTable("browser_refresh_claims").execute();
}
