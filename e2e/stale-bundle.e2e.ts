/**
 * After a deploy, a page left open asks for route chunks that no longer
 * exist. The frontend reloads once (web/src/lib/stale-bundle.ts) rather than
 * showing a broken screen, and only once, so a chunk that is really missing
 * ends on the error sheet instead of a reload loop. A deploy is simulated by
 * making the server's answer for one route's chunk fail.
 */
import type { Page } from "@playwright/test";

import { test, expect } from "./support/fixtures";
import { STATE } from "./support/harness";

test.use({ storageState: STATE.user });

/** The help page's own chunk, e.g. /assets/help-page-DqQ45WnT.js. */
const HELP_CHUNK = /\/assets\/help-page-[\w-]+\.js$/;

/** Counts the documents the page loads (the first load, then each reload). */
function countLoads(page: Page): { count: number } {
  const loads = { count: 0 };
  page.on("load", () => loads.count++);
  return loads;
}

test("a route chunk that fails to load (a deploy replaced it) reloads the page once, which recovers", async ({
  page,
}) => {
  await page.goto("/account");
  await expect(page.getByRole("heading", { level: 1, name: "Account" })).toBeVisible();
  const loads = countLoads(page);
  // The next request for the chunk fails as a 404 would for a deleted file.
  await page.route(HELP_CHUNK, (route) => route.fulfill({ status: 404, body: "" }), {
    times: 1,
  });

  await page.getByRole("button", { name: "User menu" }).click();
  await page.getByRole("menuitem", { name: "Help" }).click();

  await expect(page.getByRole("heading", { level: 1, name: "Help" })).toBeVisible();
  await expect(page).toHaveURL(/\/help$/);
  // One reload: the document loaded once more after the first.
  await expect.poll(() => loads.count).toBe(1);
  const reloadedAt = await page.evaluate(() =>
    sessionStorage.getItem("haruspex:stale-bundle-reload"),
  );
  expect(Number(reloadedAt)).toBeGreaterThan(0);
});

test("a chunk that still fails after that reload is not retried: the error sheet shows", async ({
  page,
}) => {
  const loads = countLoads(page);
  await page.route(HELP_CHUNK, (route) => route.fulfill({ status: 404, body: "" }));

  await page.goto("/help");

  await expect(
    page.getByRole("heading", { level: 1, name: "Something went wrong" }),
  ).toBeVisible();
  // The first load, and the one reload; then it stays put.
  await expect.poll(() => loads.count).toBe(2);
  await page.waitForTimeout(1_500);
  expect(loads.count).toBe(2);
});
