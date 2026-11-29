import { defineConfig, devices } from "@playwright/test";

import { APP_URL } from "./e2e/support/harness";

/**
 * Browser smoke checks against the rewritten app: the Go server built from
 * `api/`, serving the frontend built from `web/` (global setup builds both;
 * see docs/rewrite/notes/smoke.md). Global setup starts Postgres, a stub IdP
 * and the server; see e2e/global-setup.ts.
 */
export default defineConfig({
  testDir: "./e2e",
  testMatch: "**/*.e2e.ts",
  outputDir: "./test-results",
  globalSetup: "./e2e/global-setup.ts",
  globalTeardown: "./e2e/global-teardown.ts",
  // One app and one database for the whole run. Specs that write seed their
  // own rows so no check depends on another's writes, but they still share
  // one server and one database, and the order a write and a read of the
  // same page happen in should never be a matter of luck.
  workers: 1,
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  // The write checks change seeded data once per run, so a retry would run
  // against already-changed data and fail for the wrong reason.
  retries: 0,
  reporter: "list",
  use: {
    baseURL: APP_URL,
    trace: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
