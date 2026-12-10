/**
 * Every page in the app renders. Each page no other spec visits is opened
 * once, as a seeded user who may see it, and must show its level-1 heading
 * (plus a landmark of its own where the heading is shared with another page,
 * such as a competition's name). The fixture fails the check on any 5xx, any
 * unexpected failed API request or uncaught page error along the way.
 *
 * The first check keeps the lists below honest: a route added to the
 * frontend's route table (web/src/routes/route-table.tsx) fails the suite
 * until it is swept here, named as covered by another spec, or skipped with
 * a reason.
 */
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

import type { Page } from "@playwright/test";

import { test, expect } from "./support/fixtures";
import { APP_JWT_SECRET, ROOT, STATE, readSeed } from "./support/harness";

const seed = readSeed();

/**
 * A page as the route table names it: its React Router path pattern, dynamic
 * segments and all (`/competitions/:competitionId`).
 */
type Route = `/${string}`;

interface Sweep {
  route: Route;
  /** The route with its dynamic segments filled from the seed. */
  url: string;
  as: "reader" | "admin";
  /** What the page must show. */
  shows(page: Page): Promise<void>;
}

const h1 = (page: Page, name: string) =>
  expect(
    page.getByRole("heading", { level: 1, name, exact: true }),
  ).toBeVisible();

const h2 = (page: Page, name: RegExp) =>
  expect(page.getByRole("heading", { level: 2, name })).toBeVisible();

/** An unsubscribe link as the app signs one (api/internal/notify, integrations.md §5). */
function unsubscribeToken(userId: number): string {
  const data = `${userId}:competition.prop_added`;
  const signature = crypto
    .createHmac("sha256", APP_JWT_SECRET)
    .update(data)
    .digest("hex");
  return `${data}:${signature}`;
}

const SWEEP: Sweep[] = [
  {
    route: "/competitions",
    url: "/competitions",
    as: "reader",
    shows: (page) => h1(page, "Competitions"),
  },
  {
    route: "/competitions/:competitionId/forecast-stats",
    url: `/competitions/${seed.competition.id}/forecast-stats`,
    as: "reader",
    shows: async (page) => {
      await h1(page, seed.competition.name);
      await expect(page.getByText(/^Forecast stats/)).toBeVisible();
    },
  },
  {
    route: "/competitions/:competitionId/members",
    // Only a private competition has a members list.
    url: `/competitions/${seed.privateCompetition.id}/members`,
    as: "reader",
    shows: async (page) => {
      await h1(page, seed.privateCompetition.name);
      await h2(page, /^Members · 1/i);
    },
  },
  {
    route: "/competitions/:competitionId/forecast",
    url: `/competitions/${seed.competition.id}/forecast`,
    as: "reader",
    // The run's head is there whether or not anything is left to forecast.
    shows: async (page) => {
      await h1(page, seed.competition.name);
      await expect(page.getByText("Forecasting", { exact: true })).toBeVisible();
    },
  },
  {
    route: "/competitions/:competitionId/props/awaiting",
    url: `/competitions/${seed.competition.id}/props/awaiting`,
    as: "reader",
    shows: async (page) => {
      await h1(page, seed.competition.name);
      await h2(page, /^Awaiting result/i);
    },
  },
  {
    route: "/competitions/:competitionId/props/new",
    // In a public competition, only a site admin may write props.
    url: `/competitions/${seed.competition.id}/props/new`,
    as: "admin",
    shows: async (page) => {
      await h1(page, seed.competition.name);
      await h2(page, /^New prop/i);
    },
  },
  {
    route: "/competitions/:competitionId/scores/user/:userId",
    url: `/competitions/${seed.standingsCompetition.id}/scores/user/${seed.user.id}`,
    as: "reader",
    shows: async (page) => {
      await h1(page, seed.standingsCompetition.name);
      await h2(page, /^Your forecasts · 1 resolved/i);
    },
  },
  {
    route: "/props",
    url: "/props",
    as: "reader",
    shows: async (page) => {
      await h1(page, "Your props");
      await h2(page, /^Personal props/i);
    },
  },
  {
    route: "/props/new",
    url: "/props/new",
    as: "reader",
    shows: async (page) => {
      await h1(page, "Your props");
      await h2(page, /^New prop/i);
    },
  },
  {
    route: "/props/:propId",
    url: `/props/${seed.personalProp.id}`,
    as: "reader",
    shows: async (page) => {
      await h1(page, seed.personalProp.text);
      await h2(page, /^Your forecast/i);
    },
  },
  {
    route: "/props/suggest",
    url: "/props/suggest",
    as: "reader",
    shows: (page) => h1(page, "Suggest a prop"),
  },
  {
    route: "/standalone/calibration",
    url: "/standalone/calibration",
    as: "reader",
    shows: (page) => h1(page, "Calibration"),
  },
  {
    route: "/unsubscribe",
    // The page reads no session; it trusts only the signed link.
    url: `/unsubscribe?t=${encodeURIComponent(unsubscribeToken(seed.user.id))}`,
    as: "reader",
    shows: (page) => h1(page, "Stop sending new props?"),
  },
  {
    route: "/admin/announcements",
    url: "/admin/announcements",
    as: "admin",
    shows: (page) => h1(page, "Send an announcement"),
  },
  {
    route: "/admin/competitions",
    url: "/admin/competitions",
    as: "admin",
    shows: async (page) => {
      await h1(page, "Competitions");
      await h2(page, /^All competitions/i);
    },
  },
  {
    route: "/admin/feature-flags",
    url: "/admin/feature-flags",
    as: "admin",
    shows: (page) => h1(page, "Feature flags"),
  },
  {
    route: "/admin/forecast-progress",
    url: "/admin/forecast-progress",
    as: "admin",
    shows: (page) => h1(page, "Forecast progress"),
  },
  {
    route: "/admin/stats",
    url: "/admin/stats",
    as: "admin",
    shows: (page) => h1(page, "Stats"),
  },
  {
    route: "/admin/suggested-props",
    url: "/admin/suggested-props",
    as: "admin",
    shows: (page) => h1(page, "Suggested props"),
  },
  {
    route: "/admin/users/:userId",
    url: `/admin/users/${seed.user.id}`,
    as: "admin",
    shows: (page) => h1(page, seed.user.name),
  },
  {
    route: "/admin/users/:userId/email",
    url: `/admin/users/${seed.user.id}/email`,
    as: "admin",
    shows: (page) => h1(page, `Email ${seed.user.name}`),
  },
];

/** Pages another spec already renders, and which one. */
const COVERED: Record<Route, string> = {
  "/": "signed-out.e2e.ts (landing), reader.e2e.ts (dashboard)",
  "/login": "signed-out.e2e.ts, sign-in.e2e.ts",
  "/help": "signed-out.e2e.ts, reader.e2e.ts",
  "/account": "reader.e2e.ts, sign-in.e2e.ts, notification-preferences.e2e.ts",
  "/admin": "admin.e2e.ts",
  "/admin/users": "admin.e2e.ts",
  "/competitions/:competitionId": "reader.e2e.ts",
  "/competitions/:competitionId/benchmarks": "benchmarks.e2e.ts",
  "/competitions/:competitionId/benchmarks/new": "benchmarks.e2e.ts",
  "/competitions/:competitionId/benchmarks/:benchmarkId/edit": "benchmarks.e2e.ts",
  "/competitions/:competitionId/standings": "reader.e2e.ts",
  "/competitions/:competitionId/props/open": "reader.e2e.ts",
  "/competitions/:competitionId/props/resolved": "reader.e2e.ts, admin.e2e.ts",
  "/competitions/:competitionId/props/:propId":
    "reader.e2e.ts, forecast-*.e2e.ts, edit-prop.e2e.ts, resolve-props.e2e.ts",
};

/** Pages deliberately not rendered by any check, each with the reason. */
const SKIPPED: Record<Route, string> = {};

const ROUTE_TABLE = path.join(ROOT, "web", "src", "routes", "route-table.tsx");

/**
 * The routes the frontend defines: every `path: "..."` in the route table's
 * rows. Read as text, not imported: the table imports every page, and a page
 * is React code this process cannot load. The router's own "*" (the 404
 * sheet) is not in the table.
 */
function routesInTable(): Route[] {
  const source = fs.readFileSync(ROUTE_TABLE, "utf8");
  const paths = [...source.matchAll(/^\s*path:\s*"([^"]+)",?\s*$/gm)].map(
    (match) => match[1] as Route,
  );
  if (paths.length === 0) {
    throw new Error(
      `Found no routes in ${ROUTE_TABLE}: has its shape changed? Update routesInTable in e2e/routes.e2e.ts.`,
    );
  }
  return paths;
}

test("every route in the frontend's route table is swept here, covered by another spec, or skipped with a reason", () => {
  const listed = new Set<string>([
    ...SWEEP.map((sweep) => sweep.route),
    ...Object.keys(COVERED),
    ...Object.keys(SKIPPED),
  ]);
  const inTable = new Set<string>(routesInTable());
  const unlisted = [...inTable].filter((route) => !listed.has(route)).sort();
  const gone = [...listed].filter((route) => !inTable.has(route)).sort();
  expect
    .soft(
      unlisted,
      `Routes no smoke check renders: ${unlisted.join(", ")}. Add each to SWEEP in e2e/routes.e2e.ts, or to COVERED (naming the spec that renders it) or SKIPPED (with the reason).`,
    )
    .toEqual([]);
  expect(
    gone,
    `Listed in e2e/routes.e2e.ts but no longer in web/src/routes/route-table.tsx: ${gone.join(", ")}. Remove them.`,
  ).toEqual([]);
});

for (const as of ["reader", "admin"] as const) {
  test.describe(`as ${as === "reader" ? "a reader" : "an admin"}`, () => {
    test.use({ storageState: as === "reader" ? STATE.user : STATE.admin });

    for (const sweep of SWEEP.filter((sweep) => sweep.as === as)) {
      test(`${sweep.route} renders`, async ({ page }) => {
        await page.goto(sweep.url);
        await expect(page).toHaveURL(new URL(sweep.url, page.url()).toString());
        await sweep.shows(page);
      });
    }
  });
}
