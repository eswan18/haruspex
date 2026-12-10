import { test, expect } from "./support/fixtures";
import { readSeed, STATE } from "./support/harness";

test.use({ storageState: STATE.admin });

test("admin parses and saves a benchmark; a participant sees only its setup while open", async ({
  page,
  pageAs,
}) => {
  const seed = readSeed();
  const path = `/competitions/${seed.forecastCompetition.id}/standings`;
  const name = "E2E explicit baseline";
  await page.goto(path);
  await expect(page.getByRole("region", { name: "Forecast ranges" })).toHaveCount(0);
  await page.getByRole("link", { name: "Benchmarks", exact: true }).click();
  await expect(page).toHaveURL(/\/benchmarks$/);
  await page.getByRole("link", { name: "New benchmark" }).click();
  await expect(page).toHaveURL(/\/benchmarks\/new$/);
  await page.getByLabel("Benchmark name").fill(name);
  await page
    .getByLabel("Setup description")
    .fill(
      "An explicit probability per prop.\n\n> Read the question.\n> [prop title]\n>\n> Give a **whole-number** forecast.",
    );
  await page.getByText("Paste forecasts", { exact: true }).click();
  const pasteBox = page.getByLabel("Tab-separated columns", { exact: false });
  const parseButton = page.getByRole("button", { name: "Parse forecasts" });
  const createButton = page.getByRole("button", { name: "Create benchmark" });
  const invalid = [
    `${seed.binaryForecastProp.id}\t0\t60`,
    "",
    "176 0 68",
    "999999\t0\t55",
  ].join("\n");
  await pasteBox.fill(invalid);
  await expect(createButton).toBeDisabled();
  await parseButton.click();
  const issues = page.locator("details").getByRole("alert");
  await expect(issues).toContainText(
    "Line 3: Expected 3 or 4 tab-separated columns, found 1",
  );
  await expect(issues).toContainText(
    "Line 4: Prop #999999 is not in this competition",
  );
  await expect(issues.locator("strong")).toBeFocused();
  await expect(issues).toBeInViewport();
  await expect(pasteBox).toHaveValue(invalid);
  await expect(createButton).toBeDisabled();
  await expect(
    page
      .getByRole("group", {
        name: `#${seed.binaryForecastProp.id} · ${seed.binaryForecastProp.text}`,
        exact: true,
      })
      .getByRole("spinbutton"),
  ).toHaveValue("");
  await page
    .getByLabel("Tab-separated columns", { exact: false })
    .fill(
      [seed.binaryForecastProp.id, 0, 50, "Held until this prop closes."].join(
        "\t",
      ),
    );
  await parseButton.click();
  await expect(page.getByText(/Parsed 1 value into the editor/)).toBeVisible();
  await expect(issues).toHaveCount(0);
  await page.getByText(/Props without a valid value in this paste/).click();
  await expect(page.getByText(/You can submit a partial batch/)).toBeVisible();
  await createButton.click();
  await expect(
    page.getByRole("button", { name: "Save changes" }),
  ).toBeVisible();
  await expect(page).toHaveURL(/\/benchmarks\/\d+\/edit$/);
  await expect(page.locator("blockquote strong")).toHaveText("whole-number");
  const editURL = page.url();
  await page.getByRole("link", { name: "← Benchmarks" }).click();
  await expect(page.getByLabel("Benchmark name")).toHaveCount(0);
  await page.getByRole("link", { name: `Edit ${name}` }).click();
  await expect(page).toHaveURL(editURL);
  const editor = page.getByRole("group", {
    name: `#${seed.binaryForecastProp.id} · ${seed.binaryForecastProp.text}`,
    exact: true,
  });
  await expect(editor.getByRole("spinbutton")).toHaveValue("50");
  await expect(editor.getByLabel("Notes")).toHaveValue(
    "Held until this prop closes.",
  );

  await editor.getByRole("spinbutton").fill("62");
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(
    page.getByRole("status").filter({ hasText: "Saved." }),
  ).toBeVisible();
  await page.reload();
  await expect(editor.getByRole("spinbutton")).toHaveValue("62");

  // A note can be corrected on its own, independent of the benchmark setup.
  await editor.getByLabel("Notes").fill("Updated forecast rationale.");
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(
    page.getByRole("status").filter({ hasText: "Saved." }),
  ).toBeVisible();
  await page.reload();
  await expect(editor.getByLabel("Notes")).toHaveValue(
    "Updated forecast rationale.",
  );
  await expect(editor.getByRole("spinbutton")).toHaveValue("62");

  const updatedName = "E2E revised baseline";
  await page.getByRole("button", { name: "Edit benchmark details" }).click();
  await expect(page.getByLabel("Benchmark name")).toHaveValue(name);
  await page.getByLabel("Benchmark name").fill(updatedName);
  await page
    .getByLabel("Setup description")
    .fill(
      "Updated prompt.\n\n> Use a **whole-number** forecast.\n> Report the result.\n>\n> Explain your choice.",
    );
  await page.getByRole("button", { name: "Save details" }).click();
  await expect(page.getByRole("heading", { name: updatedName })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("heading", { name: updatedName })).toBeVisible();
  await expect(editor.getByLabel("Notes")).toHaveValue(
    "Updated forecast rationale.",
  );

  await page.getByRole("link", { name: "← Benchmarks" }).click();
  const chart = page.getByRole("region", { name: "Forecast ranges" });
  const includeOpen = chart.getByRole("checkbox", {
    name: "Include unreleased estimates",
  });
  await expect(chart.getByText("62%")).toHaveCount(0);
  await includeOpen.check();
  await expect(
    chart.getByRole("heading", { name: seed.binaryForecastProp.text }),
  ).toBeVisible();
  await expect(chart.getByText("62%", { exact: true })).toBeVisible();
  await includeOpen.uncheck();
  await expect(chart.getByText("62%", { exact: true })).toHaveCount(0);
  const participant = await pageAs("user");
  await participant.goto(`/competitions/${seed.forecastCompetition.id}`);
  await participant.getByRole("link", { name: "Benchmarks", exact: true }).click();
  await expect(participant).toHaveURL(/\/benchmarks$/);
  await expect(
    participant.getByRole("checkbox", { name: "Include unreleased estimates" }),
  ).toHaveCount(0);
  await expect(
    participant
      .getByRole("region", { name: "Forecast ranges" })
      .getByText("62%"),
  ).toHaveCount(0);
  await participant.getByText(updatedName, { exact: true }).click();
  await expect(participant.getByText("Updated prompt.")).toBeVisible();
  await expect(participant.locator("blockquote p")).toHaveCount(2);
  await expect(participant.locator("blockquote strong")).toHaveText(
    "whole-number",
  );
  await expect(
    participant.getByText("No forecasts released yet."),
  ).toBeVisible();
  await expect(
    participant.getByText("Updated forecast rationale."),
  ).toHaveCount(0);
  await expect(
    participant.getByRole("link", { name: "New benchmark" }),
  ).toHaveCount(0);
  await expect(
    participant.getByRole("link", { name: `Edit ${updatedName}` }),
  ).toHaveCount(0);
  await participant.goto(editURL);
  await expect(
    participant.getByText("Only competition admins can manage benchmarks."),
  ).toBeVisible();
});
