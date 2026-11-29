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
  await expect(page.getByText(/1 forecaster\b/)).toBeVisible();

  // Changed: PATCH /forecasts/{id}.
  await setBinaryForecast(page, "65");
  await page.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Forecast updated", { exact: true })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("button", { name: "65%" })).toBeVisible();
  await expect(page.getByRole("button", { name: "40%" })).toHaveCount(0);
  // Still one forecaster: the change replaced the forecast, it did not add one.
  await expect(page.getByText(/1 forecaster\b/)).toBeVisible();
});
