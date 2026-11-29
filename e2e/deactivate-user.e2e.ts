import type { Page } from "@playwright/test";

import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";

test.use({ storageState: STATE.admin });

const seed = readSeed();
const who = seed.deactivatable;

/** Whether `page`'s session is accepted: /account renders, or sends it to /login. */
async function expectSignedIn(page: Page, signedIn: boolean) {
  await page.goto("/account");
  if (signedIn) {
    await expect(page.getByRole("heading", { level: 1, name: "Account" })).toBeVisible();
    await expect(page.getByText(who.email)).toBeVisible();
  } else {
    // DECISIONS.md 31: a refused session is a signed-out one, sent to sign in.
    await expect(page.getByRole("heading", { name: "Sign in" })).toBeVisible();
    expect(new URL(page.url()).pathname).toBe("/login");
  }
  const me = await page.request.get("/api/v1/me");
  const body = (await me.json()) as { user: { id: number } | null };
  expect(body.user?.id ?? null).toBe(signedIn ? who.id : null);
}

test("deactivating a user refuses their session; reactivating lets it back in", async ({
  page,
  pageAs,
}) => {
  const theirs = await pageAs("deactivatable");
  await expectSignedIn(theirs, true);

  await page.goto(`/admin/users/${who.id}`);
  await expect(page.getByRole("heading", { level: 1, name: who.name })).toBeVisible();
  await page.getByRole("button", { name: "Deactivate account" }).click();
  await page
    .getByRole("dialog", { name: "Deactivate User?" })
    .getByRole("button", { name: "Deactivate" })
    .click();
  await expect(
    page.getByText(`User ${who.name} has been deactivated`, { exact: true }),
  ).toBeVisible();
  await page.reload();
  // Marked in the page's banner, and dated in its record.
  await expect(page.getByRole("banner").getByText("Deactivated")).toBeVisible();
  await expect(page.getByRole("button", { name: "Activate account" })).toBeVisible();

  // The same cookie, still unexpired and correctly signed, no longer works.
  await expectSignedIn(theirs, false);

  await page.getByRole("button", { name: "Activate account" }).click();
  await page
    .getByRole("dialog", { name: "Activate User?" })
    .getByRole("button", { name: "Activate" })
    .click();
  await expect(page.getByRole("button", { name: "Deactivate account" })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("button", { name: "Deactivate account" })).toBeVisible();
  await expect(page.getByRole("banner").getByText("Deactivated")).toHaveCount(0);

  await expectSignedIn(theirs, true);
});
