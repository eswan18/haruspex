import type { Page } from "@playwright/test";

import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";

test.use({ storageState: STATE.admin });

const seed = readSeed();
const NAME = "E2E Members Competition";
const candidate = seed.memberCandidate;

/** A member's row on the roster. The role column says "Admin" or nothing. */
const row = (page: Page, name: string) =>
  page.locator(".roster").filter({ hasText: name });

test("a site admin creates a private competition, then adds, promotes and removes a member", async ({
  page,
}) => {
  // Create it, private (no dates: private deadlines live on each prop).
  await page.goto("/admin/competitions");
  await page.getByRole("button", { name: "+ New competition" }).click();
  const dialog = page.getByRole("dialog", { name: "Create new competition" });
  await dialog.getByRole("textbox", { name: "Name" }).fill(NAME);
  await dialog.getByRole("radio", { name: /^Private/ }).check();
  await dialog.getByRole("button", { name: /Create competition/ }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole("link", { name: NAME })).toBeVisible();
  await page.reload();
  const link = page.getByRole("link", { name: NAME });
  await expect(link).toBeVisible();
  const competitionUrl = await link.getAttribute("href");
  expect(competitionUrl).toMatch(/^\/competitions\/\d+$/);
  const membersUrl = `${competitionUrl}/members`;

  // Its creator is its one member, an admin.
  await page.goto(membersUrl);
  await expect(page.getByRole("heading", { level: 1, name: NAME })).toBeVisible();
  await expect(page.getByRole("heading", { level: 2, name: /^Members · 1/ })).toBeVisible();
  await expect(row(page, seed.admin.name)).toContainText("Admin");

  // Add the candidate as a forecaster.
  await page.getByRole("button", { name: "+ Add member" }).click();
  const add = page.getByRole("dialog", { name: "Add Member" });
  await add.getByRole("button", { name: "Who" }).click();
  await page.getByRole("option", { name: candidate.name }).click();
  await expect(add.getByRole("radio", { name: /^Forecaster/ })).toBeChecked();
  await add.getByRole("button", { name: "Add member" }).click();
  await expect(add).toBeHidden();
  await expect(page.getByRole("heading", { level: 2, name: /^Members · 2/ })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("heading", { level: 2, name: /^Members · 2/ })).toBeVisible();
  await expect(row(page, candidate.name)).toContainText(candidate.email);
  await expect(row(page, candidate.name)).not.toContainText("Admin");

  // Promote them.
  await page.getByRole("button", { name: `Manage ${candidate.name}` }).click();
  await page.getByRole("menuitem", { name: "Promote to admin" }).click();
  await expect(page.getByText("Role updated", { exact: true })).toBeVisible();
  await page.reload();
  await expect(row(page, candidate.name)).toContainText("Admin");
  await page.getByRole("button", { name: `Manage ${candidate.name}` }).click();
  await expect(page.getByRole("menuitem", { name: "Demote to forecaster" })).toBeVisible();
  await page.keyboard.press("Escape");

  // Remove them.
  await page.getByRole("button", { name: `Manage ${candidate.name}` }).click();
  await page.getByRole("menuitem", { name: "Remove from competition" }).click();
  const confirm = page.getByRole("alertdialog", { name: "Remove member" });
  await confirm.getByRole("button", { name: "Remove" }).click();
  await expect(page.getByText("Member removed", { exact: true })).toBeVisible();
  await expect(page.getByRole("heading", { level: 2, name: /^Members · 1/ })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("heading", { level: 2, name: /^Members · 1/ })).toBeVisible();
  await expect(row(page, candidate.name)).toHaveCount(0);
});
