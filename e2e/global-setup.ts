/**
 * Boots the rewritten app against a real Postgres and a stub IdP, in this
 * order: build the frontend (when stale) and the Go server, Postgres, stub,
 * seed, app, then sign each seeded session user in through the real OAuth
 * flow. The server refuses to start unless its database's migrations match
 * its build exactly, which is why this is not Playwright's `webServer` (that
 * starts before global setup).
 *
 * Global teardown runs even when this throws part-way, and stops whatever had
 * been started. See docs/rewrite/notes/smoke.md.
 */
import fs from "node:fs";

import { Kysely, PostgresDialect, sql } from "kysely";
import { Pool } from "pg";

import type { Database } from "@/types/db_types";
import { setup as startDatabase } from "../tests/globalSetup";
import {
  APP_JWT_SECRET,
  APP_PORT,
  APP_URL,
  IDP_PORT,
  SESSION_USERS,
  STATE,
  WEB_DIST,
  appLogTail,
  assertPortFree,
  buildServer,
  buildWeb,
  clearEarlierRun,
  startApp,
  trackStub,
} from "./support/harness";
import {
  AUDIENCE,
  CLIENT_ID,
  CLIENT_SECRET,
  startIdpStub,
} from "./support/idp-stub";
import { seed, type Seed, type TestUser } from "./support/seed";
import { signIn } from "./support/sign-in";

/**
 * What the app's process inherits from this one. Nothing else: a developer's
 * shell may hold DATABASE_URL, MCP_RESOURCE_URL, a Sentry DSN, Pub/Sub
 * settings or the TEST_*_DATABASE_URLs, and the app must see none of them.
 */
const INHERITED_ENV = ["PATH", "HOME", "TMPDIR", "USER", "LANG", "TZ"];

/**
 * The Go server's whole environment (api/internal/config). No Sentry
 * (`SENTRY_DSN` unset, and `SENTRY_ENABLED=false` besides) and no Pub/Sub
 * (`PUBSUB_TOPIC` and `GCP_PROJECT_ID` unset: a notification fails at publish
 * time, is logged, and the operation that caused it carries on).
 */
function appEnv(databaseUrl: string, idpUrl: string): NodeJS.ProcessEnv {
  const inherited: Record<string, string> = {};
  for (const name of INHERITED_ENV) {
    const value = process.env[name];
    if (value !== undefined) inherited[name] = value;
  }
  return {
    ...inherited,
    // As in the cluster: Secure cookies, which Chromium accepts on
    // http://localhost.
    NODE_ENV: "production",
    DATABASE_URL: databaseUrl,
    IDP_BASE_URL: idpUrl,
    IDP_PUBLIC_URL: idpUrl,
    // As the cluster does for identity's avatar bucket: the one outside
    // origin the page's content security policy lets images come from.
    CSP_IMG_SRC: idpUrl,
    IDP_AUDIENCE: AUDIENCE,
    IDP_CLIENT_ID: CLIENT_ID,
    IDP_CLIENT_SECRET: CLIENT_SECRET,
    JWT_SECRET: APP_JWT_SECRET,
    APP_BASE_URL: APP_URL,
    MCP_RESOURCE_URL: `${APP_URL}/mcp`,
    WEB_DIST,
    SENTRY_ENABLED: "false",
    LOG_LEVEL: "info",
  };
}

export default async function globalSetup(): Promise<void> {
  const started = Date.now();
  await clearEarlierRun();
  await assertPortFree(APP_PORT);
  await assertPortFree(IDP_PORT);

  // Both builds come first: they are the likeliest to fail, and nothing has
  // been started yet that would need stopping.
  buildWeb();
  const binary = buildServer();

  process.env.TEST_USE_CONTAINERS = "true";
  await startDatabase();
  const ownerUrl = process.env.TEST_DATABASE_URL;
  const appUserUrl = process.env.TEST_RLS_DATABASE_URL;
  if (!ownerUrl || !appUserUrl) {
    throw new Error("tests/globalSetup.ts did not set the test database URLs");
  }

  fs.writeFileSync(STATE.ownerDatabaseUrl, ownerUrl);

  const stub = await startIdpStub(IDP_PORT);
  trackStub(stub);

  const db = new Kysely<Database>({
    dialect: new PostgresDialect({
      pool: new Pool({ connectionString: ownerUrl, max: 2, ssl: false }),
    }),
  });
  let data: Seed;
  let readerToken: string;
  try {
    // tests/helpers/migrator.ts records its baseline schema as a migration,
    // "00000000_bootstrap". The server's start-up check
    // (api/internal/schema) knows only migrations/, so it would refuse this
    // database as ahead of the build and exit. Production's migration table
    // has no such row: its baseline predates kysely.
    await sql`delete from kysely_migration where name = '00000000_bootstrap'`.execute(
      db,
    );
    data = await seed(db);
    fs.writeFileSync(STATE.seed, JSON.stringify(data, null, 2));
    // Only this process holds the stub's signing key, so the tokens below
    // are minted here: one for readiness, one for the wrong-audience check.
    readerToken = await stub.mintToken({
      sub: data.user.idp_user_id!,
      email: data.user.email,
    });
    fs.writeFileSync(
      STATE.wrongAudienceToken,
      await stub.mintToken({
        sub: data.user.idp_user_id!,
        email: data.user.email,
        aud: "ethanswan:other",
      }),
    );
  } finally {
    await db.destroy();
  }

  // app_user owns nothing, so row-level security applies to the app as it
  // does in production, where the app's role is not the owner either. The
  // reader's token is how readiness tells this run's app from any other
  // server on the port (see startApp).
  await startApp(binary, appEnv(appUserUrl, stub.url), {
    token: readerToken,
    user: {
      id: data.user.id,
      idp_user_id: data.user.idp_user_id!,
      email: data.user.email,
    },
  });

  // Every session the specs use comes from the real sign-in flow.
  try {
    for (const key of SESSION_USERS) {
      const who: TestUser = data[key];
      if (!who.idp_user_id) {
        throw new Error(`Seeded user ${key} has no idp_user_id`);
      }
      const [given, ...family] = who.name.split(" ");
      stub.addUser({
        sub: who.idp_user_id,
        email: who.email,
        username: who.username ?? undefined,
        given_name: given,
        family_name: family.join(" ") || undefined,
      });
      await signIn(STATE.session(key), {
        id: who.id,
        sub: who.idp_user_id,
        email: who.email,
      });
    }
  } catch (error) {
    console.error(appLogTail());
    throw error;
  }
  console.log(`e2e global setup took ${((Date.now() - started) / 1000).toFixed(1)}s`);
}
