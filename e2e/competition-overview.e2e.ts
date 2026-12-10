import { expect, test } from "./support/fixtures";
import { readSeed, STATE } from "./support/harness";

test.use({ storageState: STATE.user, viewport: { width: 390, height: 844 } });

const seed = readSeed();
const overview = `/competitions/${seed.privateCompetition.id}`;

test("the competition overview leads into the reader's remaining forecasts", async ({ page }) => {
  await page.goto(overview);
  await expect(page.getByRole("heading", { name: seed.privateCompetition.name })).toBeVisible();
  const progress = page.getByRole("progressbar");
  await expect(progress).toHaveAttribute("max", "1");
  await expect(progress).toHaveAttribute("value", "0");
  await page.getByRole("link", { name: "Forecast 1 remaining" }).click();
  await expect(page).toHaveURL(`${overview}/forecast`);
  await expect(page.getByText(seed.privateProp.text, { exact: true })).toBeVisible();
});

test("the phone menu exposes working utilities and closes when the reader navigates", async ({ page }) => {
  await page.goto(overview);
  const menu = page.getByRole("button", { name: "Menu", exact: true });
  const drawer = page.getByRole("dialog", { name: "Navigation Menu" });
  await expect(page.getByRole("button", { name: "User menu" })).toBeHidden();
  await menu.click();
  const html = page.locator("html");
  const wasDark = await html.evaluate(element => element.classList.contains("dark"));
  await drawer.getByRole("button", { name: "Toggle theme" }).click();
  if (wasDark) await expect(html).not.toHaveClass(/\bdark\b/);
  else await expect(html).toHaveClass(/\bdark\b/);
  await drawer.getByRole("button", { name: "Report a problem" }).click();
  await expect(page.getByLabel("What went wrong?")).toBeVisible();
  await page.getByRole("dialog", { name: "Report a problem" }).getByRole("button", { name: "Cancel" }).click();
  await drawer.getByRole("button", { name: "Account", exact: true }).click();
  await page.getByRole("menuitem", { name: "Account Settings" }).click();
  await expect(page).toHaveURL("/account");
  await expect(drawer).toBeHidden();

  await menu.click();
  await page.setViewportSize({ width: 1280, height: 844 });
  await expect(drawer).toBeHidden();
  await expect(menu).toBeHidden();
  await expect(page.getByRole("button", { name: "User menu" })).toBeVisible();
});
