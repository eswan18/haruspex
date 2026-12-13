import { closeProp } from "./support/db";
import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";
import { setOptionForecast } from "./support/ui";

test.use({ storageState: STATE.user });

const seed = readSeed();
const competition = seed.forecastCompetition.id;

for (const { kind, prop, values } of [
  {
    kind: "pick-one (one_of)",
    prop: seed.oneOfProp,
    values: { Red: "60", Green: "30", Blue: "10" },
  },
  {
    // No sum rule: each option is its own probability.
    kind: "pick-any (any_of)",
    prop: seed.anyOfProp,
    values: { Rain: "90", Snow: "15", Sun: "50" },
  },
]) {
  test(`forecasting a ${kind} prop survives a reload`, async ({ page }) => {
    await page.goto(`/competitions/${competition}/props/${prop.prop.id}`);
    await expect(
      page.getByRole("heading", { level: 1, name: prop.prop.text }),
    ).toBeVisible();

    for (const [option, percent] of Object.entries(values)) {
      await setOptionForecast(page, option, percent);
    }
    await page.getByRole("button", { name: "Save" }).click();
    await expect(page.getByText("Forecast saved!", { exact: true })).toBeVisible();

    await page.reload();
    for (const [option, percent] of Object.entries(values)) {
      await expect(
        page.getByRole("textbox", { name: `Your forecast for ${option}, percent` }),
      ).toHaveValue(percent);
    }
    // The field is held back while the prop is open, and shows once closed.
    await expect(page.getByText("The field average shows here once forecasting closes.")).toBeVisible();
    await expect(page.getByText(/forecaster\b/)).toHaveCount(0);
    await closeProp(prop.prop.id);
    await page.reload();
    await expect(page.getByText(/1 forecaster\b/)).toBeVisible();
  });
}
