import { test, expect } from "./support/fixtures";
import { STATE } from "./support/harness";
import { dayAhead, pickDate, shortDate } from "./support/ui";

// Season dates are picked and shown in UTC; so is this browser, so the date
// shown is the date picked.
test.use({ storageState: STATE.admin, timezoneId: "UTC" });

const NAME = "E2E Created Public Competition";

test("a site admin creates a public competition with its dates, and it survives a reload", async ({
  page,
}) => {
  const opens = dayAhead(1, 1);
  const due = dayAhead(1, 20);
  const ends = dayAhead(2, 10);

  await page.goto("/admin/competitions");
  await page.getByRole("button", { name: "+ New competition" }).click();
  const dialog = page.getByRole("dialog", { name: "Create new competition" });
  await dialog.getByRole("textbox", { name: "Name" }).fill(NAME);
  await expect(dialog.getByRole("radio", { name: /^Public/ })).toBeChecked();
  // Three "No date set" pickers, in order: opens, due, ends. Each one
  // stops being "No date set" once picked, so the first is always next.
  for (const date of [opens, due, ends]) {
    await pickDate(page, dialog.getByRole("button", { name: "No date set" }).first(), date);
  }
  await expect(dialog.getByRole("button", { name: "No date set" })).toHaveCount(0);
  await dialog.getByRole("button", { name: /Create competition/ }).click();
  await expect(dialog).toBeHidden();

  // The admin table's row shows the deadline and the end; all three dates
  // are in its tooltip.
  const listed = async () => {
    const link = page.getByRole("link", { name: NAME });
    await expect(link).toBeVisible();
    const row = page.locator(".comp").filter({ has: link });
    await expect(row.locator(".due")).toHaveText(shortDate(due));
    await expect(row.locator(".ends")).toHaveText(shortDate(ends));
    await expect(row.locator(".due")).toHaveAttribute(
      "title",
      new RegExp(`^Forecasts open: ${shortDate(opens)}`),
    );
  };
  await listed();
  await page.reload();
  await listed();

  // And it is a real competition with a page of its own.
  await page.getByRole("link", { name: NAME }).click();
  await expect(page.getByRole("heading", { level: 1, name: NAME })).toBeVisible();
});
