import { test, expect } from "./support/fixtures";
import { STATE } from "./support/harness";

test.use({ storageState: STATE.user });

test("turning a notification off on /account survives a reload", async ({ page }) => {
  await page.goto("/account");
  const on = page.getByRole("button", { name: "Announcements on" });
  const off = page.getByRole("button", { name: "Announcements off" });
  // Everyone gets announcements until they say otherwise.
  await expect(on).toHaveAttribute("aria-pressed", "true");

  await off.click();
  await expect(off).toHaveAttribute("aria-pressed", "true");
  await expect(on).toHaveAttribute("aria-pressed", "false");

  await page.reload();
  await expect(off).toHaveAttribute("aria-pressed", "true");
  await expect(on).toHaveAttribute("aria-pressed", "false");
  // The others are untouched.
  await expect(page.getByRole("button", { name: "New props on" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
});
