import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";

test.use({ storageState: STATE.admin });

const seed = readSeed();
const target = seed.flagTarget;

test("a site admin turns personal-props on for one forecaster, who then gets their props pages", async ({
  page,
  pageAs,
}) => {
  const forecaster = await pageAs("flagTarget");
  await forecaster.goto("/props");
  await expect(
    forecaster.getByRole("heading", { level: 1, name: "Not available" }),
  ).toBeVisible();

  await page.goto("/admin/feature-flags");
  const perUser = page.getByRole("button", {
    name: /^personal-props — \d+ user-level flags?$/,
  });
  await perUser.click();
  await page.getByRole("button", { name: "+ Add forecaster" }).click();
  await page
    .getByRole("combobox", { name: "Forecaster to override personal-props for" })
    .selectOption({ label: target.name });
  await page.getByRole("button", { name: `${target.name} on` }).click();
  await expect(page.getByText("User-level flag created", { exact: true })).toBeVisible();

  await page.reload();
  await perUser.click();
  await expect(page.getByRole("button", { name: `${target.name} on` })).toHaveAttribute(
    "aria-pressed",
    "true",
  );

  await forecaster.reload();
  await expect(
    forecaster.getByRole("heading", { level: 1, name: "Your props" }),
  ).toBeVisible();
  await expect(forecaster.getByRole("link", { name: "Your props" }).first()).toBeVisible();
});
