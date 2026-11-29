import { test, expect } from "./support/fixtures";
import { STATE } from "./support/harness";
import { dayAhead, pickDate, shortDate } from "./support/ui";

test.describe("with the personal-props flag on", () => {
  test.use({ storageState: STATE.user, timezoneId: "UTC" });

  test("a reader creates a personal prop, and it survives a reload", async ({
    page,
  }) => {
    const claim = "E2E personal prop created in the browser";
    const forecastsDue = new Date(dayAhead(1, 12).getTime() + 12 * 3600_000);
    const resolves = new Date(dayAhead(2, 3).getTime() + 12 * 3600_000);

    await page.goto("/props/new");
    await page.getByRole("textbox", { name: "The claim" }).fill(claim);
    await pickDate(page, page.getByRole("button", { name: "When forecasts close" }), forecastsDue);
    await pickDate(page, page.getByRole("button", { name: "When it settles" }), resolves);
    // A personal prop has no audience to email.
    await expect(page.getByRole("checkbox", { name: /Email the members/ })).toHaveCount(0);
    await page.getByRole("button", { name: /Create prop/ }).click();

    await expect(page.getByText("Prop created", { exact: true })).toBeVisible();
    await expect(page).toHaveURL(/\/props$/);
    await expect(page.getByRole("link", { name: claim })).toBeVisible();
    await page.reload();
    await page.getByRole("link", { name: claim }).click();
    await expect(page.getByRole("heading", { level: 1, name: claim })).toBeVisible();
    await expect(page.getByText(`Forecasts due ${shortDate(forecastsDue)}`)).toBeVisible();
  });
});

test.describe("with the personal-props flag off", () => {
  test.use({ storageState: STATE.session("flagless") });

  for (const url of ["/props", "/props/new"]) {
    test(`${url} shows the "Not available" sheet`, async ({ page }) => {
      await page.goto(url);
      await expect(page).toHaveURL(new RegExp(`${url}$`));
      await expect(
        page.getByRole("heading", { level: 1, name: "Not available" }),
      ).toBeVisible();
      await expect(
        page.getByText("Personal props are not turned on for your account."),
      ).toBeVisible();
      // Nor does the navbar offer the way in.
      await expect(page.getByRole("link", { name: "Your props" })).toHaveCount(0);
    });
  }
});
