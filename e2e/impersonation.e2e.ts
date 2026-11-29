import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";

test.use({ storageState: STATE.admin });

const seed = readSeed();
const target = seed.impersonationTarget;

test("a site admin views the app as a forecaster, across a reload, then stops", async ({
  page,
}) => {
  await page.goto(`/admin/users/${target.id}`);
  await page.getByRole("button", { name: "Impersonate" }).click();
  await page
    .getByRole("dialog", { name: "Impersonate User?" })
    .getByRole("button", { name: "Impersonate" })
    .click();

  await expect(page).toHaveURL(/\/$/);
  const banner = page.getByText(`Viewing as ${target.name}`, { exact: true });
  await expect(banner).toBeVisible();

  // The cookie, not page state: a reload and another page are still the target.
  await page.goto("/account");
  await expect(banner).toBeVisible();
  await expect(page.getByText(target.email)).toBeVisible();
  await expect(page.getByText(seed.admin.email)).toHaveCount(0);
  await page.reload();
  await expect(page.getByText(target.email)).toBeVisible();
  // And the target is no admin: the admin pages refuse them.
  await page.goto("/admin");
  await expect(page.getByText("Only admins can see this page.")).toBeVisible();

  await page.getByRole("button", { name: "Stop impersonating" }).click();
  await expect(page).toHaveURL(/\/admin\/users$/);
  await expect(banner).toHaveCount(0);
  await page.goto("/account");
  await expect(page.getByText(seed.admin.email)).toBeVisible();
  await page.reload();
  await expect(page.getByText(seed.admin.email)).toBeVisible();
  await expect(banner).toHaveCount(0);
});
