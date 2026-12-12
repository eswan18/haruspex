/**
 * A throwaway Postgres for tests: a Testcontainers container, every migration
 * in `db/migrations/` applied on top of the bootstrap baseline
 * (`./migrator.ts`), and the non-owner `app_user` role, created first and
 * granted only what the migrations grant it.
 *
 * Used by the smoke suite's global setup and teardown (`e2e/global-setup.ts`,
 * `e2e/global-teardown.ts`) and by `db/scripts/dump-test-schema.ts`, which
 * snapshots the result for the Go tests (`api/internal/testdb/schema.sql`).
 * Both therefore test the same database.
 *
 * `setup()` publishes the two connection strings as environment variables:
 * `TEST_DATABASE_URL` (the owner, `test_user`) and `TEST_RLS_DATABASE_URL`
 * (`app_user`, to which row-level security applies).
 *
 * Loadable by plain `node` (type stripping) as well as by Playwright: imports
 * carry their `.ts` extension and type-only imports say so.
 */
import {
  PostgreSqlContainer,
  type StartedPostgreSqlContainer,
} from "@testcontainers/postgresql";
import { Kysely, PostgresDialect, sql } from "kysely";
import { Pool } from "pg";

import type { Database } from "../types.ts";
import { createMigrator } from "./migrator.ts";

let globalContainer: StartedPostgreSqlContainer | null = null;
let globalDb: Kysely<Database> | null = null;

export async function setup(): Promise<void> {
  console.log("Setting up global PostgreSQL test container...");

  try {
    globalContainer = await new PostgreSqlContainer("postgres:16-alpine")
      // As the Go tests' database (api/internal/testdb): durability is
      // worthless in a test, and with no statistics the planner would JIT
      // compile every query over the views.
      .withCommand([
        "postgres",
        "-c", "jit=off",
        "-c", "fsync=off",
        "-c", "synchronous_commit=off",
        "-c", "full_page_writes=off",
      ])
      .withDatabase("test_forecasting")
      .withUsername("test_user")
      .withPassword("test_password")
      .withExposedPorts(5432)
      .withStartupTimeout(120000) // 2 minutes max
      .start();

    console.log("Global PostgreSQL container started");

    const connectionString = globalContainer.getConnectionUri();
    const dialect = new PostgresDialect({
      pool: new Pool({
        connectionString,
        max: 5,
        ssl: false, // No SSL for test containers
      }),
    });

    globalDb = new Kysely<Database>({ dialect });

    // A second, non-owner login role, which is what the application connects
    // as. `test_user` owns every table and so bypasses RLS entirely (a table
    // owner is exempt unless the table uses FORCE ROW LEVEL SECURITY).
    // `app_user` owns nothing, so policies apply to it.
    //
    // It is created before migrating and granted nothing here: its
    // privileges are exactly what the migrations grant it
    // (db/migrations/1796860800000_least-privilege-app-user.ts and every
    // table's own migration after it), as in staging and prod, where the role
    // exists before any migration runs. A table whose migration forgets to
    // grant is therefore invisible to the app in tests too. The RLS helper
    // functions (current_user_id, is_competition_member, ...) are SECURITY
    // DEFINER and owned by test_user, and EXECUTE is granted to PUBLIC by
    // default, so app_user can call them.
    console.log("Creating non-owner RLS test role...");
    await sql`CREATE ROLE app_user LOGIN PASSWORD 'app_password'`.execute(
      globalDb,
    );

    console.log("Running database migrations...");

    const migrator = createMigrator(globalDb);

    const { error, results } = await migrator.migrateToLatest();

    if (error) {
      console.error("Failed to migrate test database:", error);
      throw error;
    }

    if (results) {
      console.log(`Applied ${results.length} migrations successfully`);
      if (process.env.VERBOSE_TESTS === "true") {
        results.forEach(({ status, migrationName }) => {
          console.log(`  • ${migrationName}: ${status}`);
        });
      }
    }

    process.env.TEST_DATABASE_URL = connectionString;
    process.env.TEST_RLS_DATABASE_URL = `postgresql://app_user:app_password@${globalContainer.getHost()}:${globalContainer.getPort()}/${globalContainer.getDatabase()}`;

    console.log("Global test database setup complete");
  } catch (error: unknown) {
    const message = error instanceof Error ? error.message : String(error);
    // Helpful messages for the common Docker problems.
    if (message.includes("Cannot connect to the Docker daemon")) {
      throw new Error(
        "Docker daemon is not running. Please start Docker Desktop or your Docker service.",
        { cause: error },
      );
    } else if (message.includes("docker: command not found")) {
      throw new Error("Docker is not installed. Please install Docker Desktop.", {
        cause: error,
      });
    } else if (message.includes("permission denied")) {
      throw new Error(
        "Permission denied accessing Docker. Please ensure your user is in the docker group.",
        { cause: error },
      );
    } else if (message.includes("timeout")) {
      throw new Error(
        "Timeout starting PostgreSQL container. This may be due to slow network or system resources. Try again.",
        { cause: error },
      );
    } else {
      throw new Error(`Failed to start PostgreSQL test container: ${message}`, {
        cause: error,
      });
    }
  }
}

export async function teardown(): Promise<void> {
  console.log("Cleaning up global test container...");

  if (globalDb) {
    await globalDb.destroy();
    globalDb = null;
  }

  if (globalContainer) {
    await globalContainer.stop();
    globalContainer = null;
  }

  console.log("Global cleanup complete");
}
