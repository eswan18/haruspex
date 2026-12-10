import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";

test.use({ storageState: STATE.user });

const seed = readSeed();
const competitionUrl = `/competitions/${seed.competition.id}`;

test.describe("reader", () => {
  test("/ shows the dashboard with the seeded competition", async ({
    page,
  }) => {
    await page.goto("/");
    await expect(page.getByText("Public competitions")).toBeVisible();
    await expect(
      page.getByText(seed.competition.name, { exact: true }),
    ).toBeVisible();
  });

  test("the rank and compact row open their competitions, and the forecast action opens the run", async ({ page }) => {
    await page.goto("/");
    await page.getByRole("button", { name: "Not now" }).click();

    const ranked = page.locator(".season").filter({
      has: page.getByRole("link", { name: seed.standingsCompetition.name, exact: true }),
    });
    // Click at the displayed number. Its hit target is the title link stretched over it.
    await ranked.locator(".rank").click({ force: true });
    await expect(page).toHaveURL(`/competitions/${seed.standingsCompetition.id}`);

    await page.goBack();
    const compact = page.locator(".compact").filter({
      has: page.getByRole("link", { name: seed.privateCompetition.name, exact: true }),
    });
    await compact.getByText("not scored").click({ force: true });
    await expect(page).toHaveURL(`/competitions/${seed.privateCompetition.id}`);

    await page.goBack();
    await compact.getByRole("link", { name: "Forecast 1 remaining" }).click();
    await expect(page).toHaveURL(`/competitions/${seed.privateCompetition.id}/forecast`);
  });

  test("the competition overview shows its name and links to its prop lists", async ({
    page,
  }) => {
    await page.goto(competitionUrl);
    await expect(
      page.getByRole("heading", { level: 1, name: seed.competition.name }),
    ).toBeVisible();
    // The counts beside these links are deliberately not checked here.
    await expect(
      page.getByRole("link", { name: /Open questions/ }),
    ).toHaveAttribute("href", `${competitionUrl}/props/open`);
    await expect(page.getByRole("link", { name: /Resolved/ })).toHaveAttribute(
      "href",
      `${competitionUrl}/props/resolved`,
    );
  });

  test("the open props list, unfiltered, lists the open prop and not the resolved one", async ({
    page,
  }) => {
    await page.goto(`${competitionUrl}/props/open`);
    // The default cut is "To do", which drops what the reader has forecast
    // (the forecast check below moves the open prop out of it), so ask for All.
    await page.getByRole("button", { name: "All", exact: true }).click();
    await expect(page.getByText(seed.openProp.text)).toBeVisible();
    // Resolved before the season's deadline: settled, so no longer open.
    await expect(page.getByText(seed.resolvedProp.text)).toHaveCount(0);
  });

  test("resolved questions show the reader’s forecast and outcome before opening scoring details", async ({
    page,
  }) => {
    await page.goto(`${competitionUrl}/props/resolved`);
    const table = page.getByRole("table", { name: "Resolved questions" });
    const row = table.getByRole("row").filter({ has: page.getByRole("link", { name: seed.resolvedProp.text }) });
    await expect(table.getByRole("columnheader", { name: "Your forecast" })).toBeVisible();
    await expect(row.getByRole("cell", { name: "80%", exact: true })).toBeVisible();
    await expect(row.getByRole("cell", { name: "Yes", exact: true })).toBeVisible();
    await expect(table.getByText(seed.openProp.text)).toHaveCount(0);
    await expect(table.getByText("Brier penalty")).toHaveCount(0);

    await page.getByRole("checkbox", { name: "Show scoring details" }).check();
    await expect(table.getByText("0.040", { exact: true })).toBeVisible();
    await row.getByRole("link").click();
    await expect(page).toHaveURL(`${competitionUrl}/props/${seed.resolvedProp.id}`);
  });

  test("forecasting an open prop at 70% survives a reload", async ({
    page,
  }) => {
    await page.goto(`${competitionUrl}/props/${seed.openProp.id}`);
    await expect(page.getByText("Not set")).toBeVisible();

    await page.getByRole("button", { name: "—" }).click();
    await page
      .getByRole("textbox", { name: "Your forecast, percent" })
      .fill("70");
    await page
      .getByRole("textbox", { name: "Your forecast, percent" })
      .press("Enter");
    await page.getByRole("button", { name: "Save" }).click();
    await expect(
      page.getByText("Forecast recorded", { exact: true }),
    ).toBeVisible();

    await page.reload();
    await expect(page.getByRole("button", { name: "70%" })).toBeVisible();
    await expect(
      page.getByText("Your forecast", { exact: true }).first(),
    ).toBeVisible();
  });

  test("standings rank the reader with their score", async ({ page }) => {
    await page.goto(`/competitions/${seed.standingsCompetition.id}/standings`);
    await expect(page.getByText("0.040").first()).toBeVisible();
    await expect(page.getByText(/of 1 ·/)).toBeVisible();
    await expect(
      page.getByRole("button", { name: /E2E Reader/ }),
    ).toBeVisible();
  });

  test("/account shows the reader's name", async ({ page }) => {
    await page.goto("/account");
    await expect(page.getByText("E2E Reader").first()).toBeVisible();
    await expect(page.getByText("reader@example.com")).toBeVisible();
  });

  test("/help renders", async ({ page }) => {
    await page.goto("/help");
    await expect(page).toHaveURL(/\/help$/);
    await expect(
      page.getByRole("heading", { level: 1, name: "Help" }),
    ).toBeVisible();
  });

  test("/admin refuses a non-admin with a No access page", async ({ page }) => {
    await page.goto("/admin");
    // Not a redirect: the admin guard renders the "No access" sheet in place.
    await expect(page).toHaveURL(/\/admin$/);
    await expect(
      page.getByText("Only admins can see this page."),
    ).toBeVisible();
    await expect(page.getByText("No access")).toBeVisible();
  });
});
