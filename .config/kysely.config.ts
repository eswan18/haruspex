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

import { checkedSsl } from "../db/runner/ssl";

export default defineConfig({
  // A factory, so `migrate make` works with no database configured.
  kysely: () => {
    const connectionString = process.env.DATABASE_URL;
    if (!connectionString) {
      throw new Error("DATABASE_URL is not set: which database should this migrate?");
    }
    // The runner's TLS rule (db/runner/ssl.ts): none for localhost,
    // 127.0.0.1 or ::1, and otherwise a verified certificate. It throws if
    // the string's own parameters would undo that without saying so.
    return new Kysely({
      dialect: new PostgresDialect({
        pool: new Pool({ connectionString, max: 10, ssl: checkedSsl(connectionString) }),
      }),
    });
  },
  // Relative to this file's directory.
  migrations: { migrationFolder: "../db/migrations" },
});
