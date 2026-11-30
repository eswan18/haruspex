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
  // One app and one database for the whole run. Spec FILES run side by side,
  // which is safe because each spec that writes seeds its own rows and no
  // check depends on another file's writes; the tests inside one file still
  // run in order, one at a time (fullyParallel is off), because there the
  // order of a write and a read of the same page must not be a matter of
  // luck. Four workers took the suite from about 130 s to 37 s. A new spec
  // that writes to rows another spec reads will fail here now and then:
  // give it its own seed rows, do not turn this back down.
  workers: 4,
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
