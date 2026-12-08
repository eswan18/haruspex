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
  await page.getByRole("link", { name: "New benchmark" }).click();
  await expect(page).toHaveURL(/\/benchmarks\/new$/);
  await page.getByLabel("Benchmark name").fill(name);
  await page
    .getByLabel("Setup description")
    .fill(
      "An explicit probability per prop.\n\n> Read the question.\n> [prop title]\n>\n> Give a **whole-number** forecast.",
    );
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

  const participant = await pageAs("user");
  await participant.goto(path);
  await participant.getByText(name, { exact: true }).click();
  await expect(
    participant.getByText("An explicit probability per prop."),
  ).toBeVisible();
  await expect(participant.locator("blockquote p")).toHaveCount(2);
  await expect(participant.locator("blockquote strong")).toHaveText(
    "whole-number",
  );
  await expect(
    participant.getByText("No forecasts released yet."),
  ).toBeVisible();
  await expect(
    participant.getByText("Held until this prop closes."),
  ).toHaveCount(0);
  await expect(
    participant.getByRole("link", { name: "New benchmark" }),
  ).toHaveCount(0);
  await expect(
    participant.getByRole("link", { name: `Edit ${name}` }),
  ).toHaveCount(0);
  await participant.goto(editURL);
  await expect(
    participant.getByText("Only competition admins can manage benchmarks."),
  ).toBeVisible();
});
