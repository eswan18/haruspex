import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";

test.use({ storageState: STATE.user });

const seed = readSeed();

test("a reader suggests a prop; an admin accepts it and is taken to a new-prop form filled from it", async ({
  page,
  pageAs,
}) => {
  const claim = "E2E suggested: the river freezes before February";
  const notes = "Settled by the city's ice report.";

  await page.goto("/props/suggest");
  await page.getByRole("textbox", { name: "The claim" }).fill(claim);
  await page.getByRole("textbox", { name: "Notes · optional" }).fill(notes);
  await page.getByRole("button", { name: "Send suggestion" }).click();
  await expect(page.getByText("Suggestion sent", { exact: true })).toBeVisible();

  // The admin sees it, from the database, waiting for review.
  const admin = await pageAs("admin");
  await admin.goto("/admin/suggested-props");
  const suggestion = admin.getByRole("article").filter({ hasText: claim });
  await expect(suggestion).toContainText(notes);
  await expect(suggestion).toContainText(`Suggested by ${seed.user.name}`);

  await suggestion.getByRole("button", { name: "Accept" }).click();
  const offer = admin.getByRole("dialog", { name: "Create a prop now?" });
  await expect(offer).toBeVisible();
  // One button per competition the admin may write props in.
  await offer
    .getByRole("button", { name: new RegExp(`^${seed.adminCompetition.name}`) })
    .click();

  await expect(admin).toHaveURL(
    new RegExp(`/competitions/${seed.adminCompetition.id}/props/new\\?from=\\d+$`),
  );
  await expect(admin.getByRole("textbox", { name: "The claim" })).toHaveValue(claim);
  await expect(admin.getByRole("textbox", { name: "Notes · optional" })).toHaveValue(notes);

  // The acceptance itself was saved.
  await admin.goto("/admin/suggested-props");
  await expect(admin.getByText("Nothing left to review.")).toBeVisible();
  await admin.getByRole("button", { name: /^Reviewed · \d+/ }).click();
  await expect(admin.getByRole("article").filter({ hasText: claim })).toBeVisible();
});
