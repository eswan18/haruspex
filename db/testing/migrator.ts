/**
 * The test harness's kysely migrator: a bootstrap migration that recreates the
 * baseline schema the real migrations were written on top of
 * (`./000000000000_create-initial-schema.ts`, recorded as
 * `00000000_bootstrap`), then every migration in `db/migrations/`.
 *
 * The bootstrap is not a migration and must never reach the image; the runner
 * build refuses it (`db/scripts/build-migration-runner.ts`).
 */
import { promises as fs } from "node:fs";
import * as path from "node:path";
import { fileURLToPath } from "node:url";

import type { Kysely } from "kysely";
import {
  FileMigrationProvider,
  Migrator,
  type Migration,
  type MigrationProvider,
} from "kysely/migration";

/** `db/migrations/`, wherever the caller's working directory is. */
const MIGRATIONS_DIR = fileURLToPath(new URL("../migrations", import.meta.url));

/** The name the bootstrap is recorded under; it sorts before every migration. */
export const BOOTSTRAP_NAME = "00000000_bootstrap";

/** The files in `db/migrations/`, with the bootstrap prepended. */
class BootstrapThenFilesProvider implements MigrationProvider {
  async getMigrations(): Promise<Record<string, Migration>> {
    const files = await new FileMigrationProvider({
      fs,
      path,
      migrationFolder: MIGRATIONS_DIR,
    }).getMigrations();

    const bootstrap = (await import(
      "./000000000000_create-initial-schema.ts"
    )) as Migration;

    // Migrator sorts by name, so the bootstrap runs first.
    return { [BOOTSTRAP_NAME]: bootstrap, ...files };
  }
}

export function createMigrator(db: Kysely<any>): Migrator {
  return new Migrator({ db, provider: new BootstrapThenFilesProvider() });
}
