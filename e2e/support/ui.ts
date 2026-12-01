/**
 * The few interactions several specs share, done the way a reader does them.
 */
import { expect, type Locator, type Page } from "@playwright/test";

/**
 * Types `percent` into a binary prop's forecast field. The field opens from
 * the button showing the current value ("—" when there is none).
 */
export async function setBinaryForecast(page: Page, percent: string) {
  await page.getByRole("button", { name: /^(—|\d+%)$/ }).click();
  const box = page.getByRole("textbox", { name: "Your forecast, percent" });
  await box.fill(percent);
  await box.press("Enter");
}

/** Types `percent` into one option's field on a choice prop. */
export async function setOptionForecast(
  page: Page,
  option: string,
  percent: string,
) {
  const box = page.getByRole("textbox", {
    name: `Your forecast for ${option}, percent`,
  });
  await box.click();
  await box.fill(percent);
  await box.press("Enter");
}

const MONTHS = [
  "January", "February", "March", "April", "May", "June",
  "July", "August", "September", "October", "November", "December",
];

function ordinal(day: number): string {
  if (day % 100 >= 11 && day % 100 <= 13) return `${day}th`;
  return `${day}${["th", "st", "nd", "rd"][day % 10] ?? "th"}`;
}

/**
 * The 1st..28th of the month `monthsAhead` after this one, at midnight UTC:
 * a date every calendar can show and that is safely in the future for
 * `monthsAhead >= 1`.
 */
export function dayAhead(monthsAhead: number, day: number): Date {
  const now = new Date();
  return new Date(
    Date.UTC(now.getUTCFullYear(), now.getUTCMonth() + monthsAhead, day),
  );
}

/** "Dec 20, 2026": how the app's `LocalDate` prints a date, in UTC. */
export function shortDate(date: Date): string {
  return date.toLocaleDateString("en-US", {
    month: "short",
    day: "numeric",
    year: "numeric",
    timeZone: "UTC",
  });
}

/**
 * Opens the date picker behind `trigger`, steps forward a month at a time
 * until `date` is on show, and clicks it. The plain date picker closes
 * itself; the date-and-time picker, the one with an hour field, stays open
 * and is closed with Escape (its hour stays at the default, 12:00 UTC).
 *
 * Which kind it is is read from the open calendar before the day is clicked,
 * not from whether a calendar is still on screen after: the plain one stays
 * on screen while it fades out, and an Escape sent then can arrive once it
 * has gone and close the dialog it was opened from instead.
 */
export async function pickDate(page: Page, trigger: Locator, date: Date) {
  await trigger.click();
  const label = `${MONTHS[date.getUTCMonth()]} ${ordinal(date.getUTCDate())}, ${date.getUTCFullYear()}`;
  const day = page.getByRole("button", { name: new RegExp(label) });
  const nextMonth = page.getByRole("button", { name: /next month/i });
  for (let step = 0; step < 24 && !(await day.isVisible()); step++) {
    await nextMonth.click();
  }
  await expect(day).toBeVisible();
  const staysOpen =
    (await page.getByRole("spinbutton", { name: /^Hour/ }).count()) > 0;
  await day.click();
  if (staysOpen) await page.keyboard.press("Escape");
  await expect(nextMonth).toBeHidden();
}
