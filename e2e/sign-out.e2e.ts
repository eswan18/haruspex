import type { Page } from "@playwright/test";

import { test, expect } from "./support/fixtures";
import { STATE } from "./support/harness";

// Signing out clears this browser's cookie only; the session other specs load
// from the same storage state is unaffected.
test.use({ storageState: STATE.user });

async function signOut(page: Page) {
  await page.goto("/account");
  await expect(page.getByText("reader@example.com")).toBeVisible();
  await page.getByRole("button", { name: "User menu" }).click();
  await page.getByRole("menuitem", { name: "Log out" }).click();
  await expect(page).toHaveURL(/\/login$/);
  await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
}

test("signing out from the user menu signs the browser out, across a reload", async ({
  page,
  context,
  apiErrors,
}) => {
  // FINDING F2 (notes/smoke.md): the frontend asks for the personal-props
  // flag once more as the session ends, and the server refuses it. The
  // strict version of this check is the fixme below.
  apiErrors.allow({
    method: "GET",
    path: "/api/v1/me/feature-flags/personal-props",
    status: 401,
  });
  await signOut(page);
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

// FINDING F2 (notes/smoke.md): signing out sends GET /api/v1/me/feature-flags/personal-props as an anonymous caller, which 401s.
test.fixme("signing out makes no request the server refuses", async ({ page }) => {
  await signOut(page);
  // Give anything sign-out set off time to land before the fixture checks.
  await page.waitForLoadState("networkidle");
});
