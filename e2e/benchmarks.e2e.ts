import { test, expect } from "./support/fixtures";
import { readSeed, STATE } from "./support/harness";

test.use({ storageState: STATE.admin });

test("admin previews and saves a benchmark; a participant sees only its setup while open", async ({
  page,
  pageAs,
}) => {
  const seed = readSeed();
  const path = `/competitions/${seed.forecastCompetition.id}/standings`;
  const name = "E2E explicit baseline";
  await page.goto(path);
  await page.getByRole("button", { name: "Manage benchmarks" }).click();
  await page.getByLabel("Benchmark name").fill(name);
  await page
    .getByLabel("Setup description")
    .fill("An explicit probability per prop.");
  await page.getByText("Paste forecasts", { exact: true }).click();
  await page
    .getByLabel("Tab-separated columns", { exact: false })
    .fill(
      [seed.binaryForecastProp.id, 0, 50, "Held until this prop closes."].join(
        "\t",
      ),
    );
  await page.getByRole("button", { name: "Preview in editor" }).click();
  await expect(page.getByText(/Review 1 pasted/)).toBeVisible();
  await page.getByRole("button", { name: "Create benchmark" }).click();
  await expect(
    page.getByRole("button", { name: "Save changes" }),
  ).toBeVisible();
  const editor = page.getByRole("group", {
    name: `#${seed.binaryForecastProp.id} · ${seed.binaryForecastProp.text}`,
    exact: true,
  });
  await expect(editor.getByRole("spinbutton")).toHaveValue("50");
  await expect(editor.getByLabel("Notes")).toHaveValue(
    "Held until this prop closes.",
  );

  const participant = await pageAs("user");
  await participant.goto(path);
  await participant.getByText(name, { exact: true }).click();
  await expect(
    participant.getByText("An explicit probability per prop."),
  ).toBeVisible();
  await expect(
    participant.getByText("No forecasts released yet."),
  ).toBeVisible();
  await expect(
    participant.getByText("Held until this prop closes."),
  ).toHaveCount(0);
  await expect(
    participant.getByRole("button", { name: "Manage benchmarks" }),
  ).toHaveCount(0);
});
