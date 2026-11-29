/**
 * The server, not the page, is what closes a prop. Each check opens a prop
 * while it still takes forecasts, has the world move on behind the page's
 * back (the deadline passes; an admin settles it), and then saves: the page
 * must show the server's refusal, in its words (docs/rewrite/API.md §4.5).
 */
import { test, expect } from "./support/fixtures";
import { ownerQuery } from "./support/db";
import { STATE, readSeed } from "./support/harness";
import { setBinaryForecast } from "./support/ui";

test.use({ storageState: STATE.user });

const seed = readSeed();
const base = `/competitions/${seed.refusalCompetition.id}/props`;

test("a forecast saved after the deadline has passed is refused with the server's message", async ({
  page,
  apiErrors,
}) => {
  apiErrors.allow({ method: "POST", path: "/api/v1/forecasts", status: 400 });
  await page.goto(`${base}/${seed.deadlineProp.id}`);
  await expect(page.getByText("Not set")).toBeVisible();
  await setBinaryForecast(page, "55");

  // The deadline passes while the reader is deciding.
  await ownerQuery(
    "update props set forecasts_due_date = now() - interval '1 minute' where id = $1",
    [seed.deadlineProp.id],
  );
  await page.getByRole("button", { name: "Save" }).click();

  await expect(
    page.getByText("Cannot create forecasts past the due date", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("Forecast recorded")).toHaveCount(0);

  // Nothing was written, and the page now knows the prop is closed.
  await page.reload();
  await expect(
    page.getByText("You did not forecast this one before the deadline."),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "—" })).toBeDisabled();
  const rows = await ownerQuery("select id from forecasts where prop_id = $1", [
    seed.deadlineProp.id,
  ]);
  expect(rows).toEqual([]);
});

test("a forecast saved after the prop was resolved is refused with the server's message", async ({
  page,
  apiErrors,
}) => {
  apiErrors.allow({ method: "POST", path: "/api/v1/forecasts", status: 400 });
  await page.goto(`${base}/${seed.settledProp.id}`);
  await expect(page.getByText("Not set")).toBeVisible();
  await setBinaryForecast(page, "55");

  // An admin settles it while the reader is deciding.
  await ownerQuery(
    "insert into resolutions (prop_id, resolution, user_id) values ($1, true, $2)",
    [seed.settledProp.id, seed.admin.id],
  );
  await page.getByRole("button", { name: "Save" }).click();

  await expect(
    page.getByText("This prop has been resolved; forecasts are closed", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(page.getByText("Forecast recorded")).toHaveCount(0);

  await page.reload();
  await expect(
    page.getByRole("heading", { level: 2, name: /^Resolved · Yes/ }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "—" })).toBeDisabled();
  const rows = await ownerQuery("select id from forecasts where prop_id = $1", [
    seed.settledProp.id,
  ]);
  expect(rows).toEqual([]);
});
