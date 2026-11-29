import type { Page } from "@playwright/test";

import { test, expect } from "./support/fixtures";
import { STATE } from "./support/harness";

// Signing out clears this browser's cookie only; the session other specs load
// from the same storage state is unaffected.
test.use({ storageState: STATE.user });

async function openAccount(page: Page) {
  await page.goto("/account");
  await expect(page.getByText("reader@example.com")).toBeVisible();
}

async function logOut(page: Page) {
  await page.getByRole("button", { name: "User menu" }).click();
  await page.getByRole("menuitem", { name: "Log out" }).click();
  await expect(page).toHaveURL(/\/login$/);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
}

/**
 * Records every `/api/v1` request the page sends from now on (aborted ones
 * included), and waits for them to stop.
 */
function recordApiRequests(page: Page) {
  const sent: string[] = [];
  let inFlight = 0;
  let lastActivity = Date.now();
  const settled = () => {
    inFlight -= 1;
    lastActivity = Date.now();
  };
  const isApi = (url: string) => new URL(url).pathname.startsWith("/api/v1/");
  page.on("request", (request) => {
    if (!isApi(request.url())) return;
    sent.push(`${request.method()} ${new URL(request.url()).pathname}`);
    inFlight += 1;
    lastActivity = Date.now();
  });
  page.on("requestfinished", (request) => isApi(request.url()) && settled());
  page.on("requestfailed", (request) => isApi(request.url()) && settled());
  return {
    sent,
    /** Resolves once nothing has been in flight for half a second. */
    quiet: () =>
      expect
        .poll(() => inFlight === 0 && Date.now() - lastActivity >= 500, {
          intervals: [100],
        })
        .toBe(true),
  };
}

test("signing out from the user menu signs the browser out, across a reload", async ({
  page,
  context,
}) => {
  await openAccount(page);
  await logOut(page);
  // The session cookie is gone. (The refresh token is left behind, as the old
  // app left it: platform.md T5, DECISIONS.md 36.)
  const cookies = (await context.cookies()).map((cookie) => cookie.name);
  expect(cookies).not.toContain("token");

  await page.reload();
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await page.goto("/account");
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await expect(page).toHaveURL(/\/login\?redirect=%2Faccount$/);
  await page.goto("/");
  await expect(page.getByRole("link", { name: "Sign in to forecast" })).toBeVisible();
  const me = await page.request.get("/api/v1/me");
  expect(await me.json()).toEqual({ user: null, impersonating: false });
});

// FINDING F2 (notes/smoke.md), fixed: signing out used to send GET
// /api/v1/me/feature-flags/personal-props with no session (401), and the
// account page's own reads as it was taken down.
test("signing out sends nothing that needs a session", async ({ page }) => {
  await openAccount(page);
  const api = recordApiRequests(page);
  await api.quiet();
  api.sent.length = 0;

  await logOut(page);
  await api.quiet();

  // Signing out, who the reader is now, and the deployment's settings. The
  // fixture also fails the test on any request the server refused.
  expect([...new Set(api.sent)].sort()).toEqual([
    "GET /api/v1/config",
    "GET /api/v1/me",
    "POST /api/v1/logout",
  ]);
});
