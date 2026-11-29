import crypto from "node:crypto";

import { test, expect } from "./support/fixtures";
import { ownerQuery } from "./support/db";
import { APP_JWT_SECRET, readSeed } from "./support/harness";

const seed = readSeed();
const who = seed.unsubscriber;
const TYPE = "competition.prop_added";

/**
 * An unsubscribe token as the app signs one (integrations.md §5):
 * `{userId}:{type}:{hex HMAC-SHA256 of "{userId}:{type}" under JWT_SECRET}`.
 */
function unsubscribeToken(userId: number, type: string): string {
  const data = `${userId}:${type}`;
  const signature = crypto
    .createHmac("sha256", APP_JWT_SECRET)
    .update(data)
    .digest("hex");
  return `${data}:${signature}`;
}

/** The unsubscriber's stored choice for TYPE: true, false, or null (none made). */
async function storedChoice(): Promise<boolean | null> {
  const rows = await ownerQuery<{ enabled: boolean }>(
    "select enabled from notification_preferences where user_id = $1 and notification_type = $2",
    [who.id, TYPE],
  );
  return rows.length === 0 ? null : rows[0].enabled;
}

test("an unsubscribe link only asks; pressing the button turns the notification off", async ({
  page,
  pageAs,
}) => {
  const url = `/unsubscribe?t=${encodeURIComponent(unsubscribeToken(who.id, TYPE))}`;

  // Opened with no session at all, as from a mail client.
  await page.goto(url);
  await expect(
    page.getByRole("heading", { level: 1, name: "Stop sending new props?" }),
  ).toBeVisible();
  await expect(page.getByText("Nothing is switched off until you press it.")).toBeVisible();
  // Mail scanners follow links: loading the page must write nothing.
  await page.reload();
  await expect(page.getByRole("button", { name: "Turn it off" })).toBeVisible();
  expect(await storedChoice()).toBeNull();
  const account = await pageAs("unsubscriber");
  await account.goto("/account");
  await expect(account.getByRole("button", { name: "New props on" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );

  await page.getByRole("button", { name: "Turn it off" }).click();
  await expect(
    page.getByRole("heading", { level: 1, name: "No more new props" }),
  ).toBeVisible();
  expect(new URL(page.url()).searchParams.get("done")).toBe("off");
  expect(await storedChoice()).toBe(false);
  await page.reload();
  await expect(
    page.getByRole("heading", { level: 1, name: "No more new props" }),
  ).toBeVisible();

  // The reader's own account page agrees.
  await account.reload();
  await expect(account.getByRole("button", { name: "New props off" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
});
