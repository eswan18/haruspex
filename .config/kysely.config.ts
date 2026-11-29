/**
 * kysely-ctl's config, for writing and running migrations by hand from the
 * repository root (kysely-ctl finds this file there):
 *
 *   npm exec kysely migrate make <description>       new file in db/migrations/
 *   DATABASE_URL='...' npm exec kysely migrate up    apply them to a database
 *
 * Deployed databases are migrated by the image's `migrate` initContainer
 * (`db/runner/runner.ts`), not by this. After adding a migration, regenerate
 * both manifests: `node db/scripts/generate-migration-manifest.ts`, and
 * `go generate ./internal/schema` in `api/`.
 */
import { Kysely, PostgresDialect } from "kysely";
import { defineConfig } from "kysely-ctl";
import { Pool } from "pg";

export default defineConfig({
  // A factory, so `migrate make` works with no database configured.
  kysely: () => {
    const connectionString = process.env.DATABASE_URL;
    if (!connectionString) {
      throw new Error("DATABASE_URL is not set: which database should this migrate?");
    }
    // A database on localhost has no TLS; anything else (Neon) does, without
    // certificate pinning.
    const ssl = connectionString.includes("localhost")
      ? false
      : { rejectUnauthorized: false };
    return new Kysely({
      dialect: new PostgresDialect({
        pool: new Pool({ connectionString, max: 10, ssl }),
      }),
    });
  },
  // Relative to this file's directory.
  migrations: { migrationFolder: "../db/migrations" },
});
