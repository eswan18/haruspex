import type { Page } from "@playwright/test";

import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";

test.use({ storageState: STATE.admin });

const seed = readSeed();
const base = `/competitions/${seed.adminCompetition.id}/props`;

/** The prop page's status line, the level-2 heading that opens its sheet. */
const status = (page: Page, name: RegExp) =>
  page.getByRole("heading", { level: 2, name });

async function openResolve(page: Page) {
  await page.getByRole("button", { name: "Resolve", exact: true }).click();
  return page.getByRole("dialog", { name: "Resolve proposition" });
}

test.describe("settling props as a site admin", () => {
  test("resolving a binary prop true survives a reload", async ({ page }) => {
    await page.goto(`${base}/${seed.resolveTrueProp.id}`);
    await expect(status(page, /^Open/)).toBeVisible();

    const dialog = await openResolve(page);
    await dialog.getByRole("radio", { name: "True" }).check();
    await dialog.getByRole("button", { name: /^Resolve/ }).click();

    await expect(page.getByText("Resolution updated!", { exact: true })).toBeVisible();
    await expect(status(page, /^Resolved · Yes/)).toBeVisible();
    await page.reload();
    await expect(status(page, /^Resolved · Yes/)).toBeVisible();
  });

  test("resolving a pick-one prop with its winner survives a reload", async ({
    page,
  }) => {
    await page.goto(`${base}/${seed.resolveChoiceProp.prop.id}`);
    await expect(status(page, /^Open/)).toBeVisible();

    const dialog = await openResolve(page);
    await dialog.getByRole("radio", { name: "Resolved", exact: true }).check();
    await dialog.getByRole("radio", { name: "South" }).check();
    await dialog.getByRole("button", { name: /^Resolve/ }).click();

    await expect(page.getByText("Resolution updated!", { exact: true })).toBeVisible();
    const settled = async () => {
      await expect(status(page, /^Resolved/)).toBeVisible();
      await expect(page.getByText("South · Yes")).toBeVisible();
      await expect(page.getByText("North · No")).toBeVisible();
      await expect(page.getByText("East · No")).toBeVisible();
    };
    await settled();
    await page.reload();
    await settled();
  });

  test("voiding a prop survives a reload", async ({ page }) => {
    await page.goto(`${base}/${seed.voidProp.id}`);
    await expect(status(page, /^Open/)).toBeVisible();

    const dialog = await openResolve(page);
    await dialog.getByRole("radio", { name: "Void" }).check();
    await dialog.getByRole("button", { name: /^Void/ }).click();

    await expect(page.getByText("Resolution updated!", { exact: true })).toBeVisible();
    const voided = async () => {
      await expect(status(page, /^Voided/)).toBeVisible();
      await expect(
        page.getByText("This prop was voided, so it takes no forecasts."),
      ).toBeVisible();
    };
    await voided();
    await page.reload();
    await voided();
  });

  test("unresolving a resolved prop reopens it, and that survives a reload", async ({
    page,
  }) => {
    await page.goto(`${base}/${seed.unresolveProp.id}`);
    await expect(status(page, /^Resolved · Yes/)).toBeVisible();

    const dialog = await openResolve(page);
    await expect(dialog.getByRole("radio", { name: "True" })).toBeChecked();
    await dialog.getByRole("radio", { name: "Unresolved" }).check();
    await dialog.getByRole("button", { name: /^Unresolve/ }).click();

    await expect(page.getByText("Prop unresolved!", { exact: true })).toBeVisible();
    await expect(status(page, /^Open/)).toBeVisible();
    await page.reload();
    await expect(status(page, /^Open/)).toBeVisible();
    // Open again, so it takes forecasts again.
    await expect(page.getByRole("button", { name: "—" })).toBeEnabled();
  });
});
