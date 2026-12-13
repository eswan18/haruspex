import { ownerQuery } from "./support/db";
import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";
import { setBinaryForecast } from "./support/ui";

test.use({ storageState: STATE.user });

const seed = readSeed();
const propUrl = `/competitions/${seed.forecastCompetition.id}/props/${seed.binaryForecastProp.id}`;

test("forecasting a binary prop, then changing it, survives each reload", async ({
  page,
}) => {
  await page.goto(propUrl);
  await expect(
    page.getByRole("heading", { level: 1, name: seed.binaryForecastProp.text }),
  ).toBeVisible();
  await expect(page.getByText("Not set")).toBeVisible();

  // First forecast: POST /forecasts.
  await setBinaryForecast(page, "40");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Forecast recorded", { exact: true })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("button", { name: "40%" })).toBeVisible();
  // The field is held back while the prop is open.
  await expect(page.getByText("Everyone else’s forecasts show here once forecasting closes.")).toBeVisible();
  await expect(page.getByText(/forecaster\b/)).toHaveCount(0);

  // Changed: PATCH /forecasts/{id}.
  await setBinaryForecast(page, "65");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Forecast updated", { exact: true })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("button", { name: "65%" })).toBeVisible();
  await expect(page.getByRole("button", { name: "40%" })).toHaveCount(0);
  // Still one forecaster: the change replaced the forecast, it did not add one.
  // Asked of the database, as the page holds the count back while the prop is
  // open, and the benchmarks spec needs it open.
  expect(
    await ownerQuery("SELECT forecast::float8 FROM forecasts WHERE prop_id = $1", [
      seed.binaryForecastProp.id,
    ]),
  ).toEqual([{ forecast: 0.65 }]);
});
