import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";

test.use({ storageState: STATE.admin });

const seed = readSeed();

test("a site admin edits a prop's claim and notes, and the edit survives a reload", async ({
  page,
}) => {
  const claim = "E2E prop to edit, now edited";
  const notes = "Settled by whoever edited it.";
  await page.goto(
    `/competitions/${seed.adminCompetition.id}/props/${seed.editableProp.id}`,
  );
  await expect(
    page.getByRole("heading", { level: 1, name: seed.editableProp.text }),
  ).toBeVisible();

  await page.getByRole("button", { name: "Edit prop" }).click();
  const dialog = page.getByRole("dialog", { name: "Edit proposition" });
  await dialog.getByRole("textbox", { name: "The claim" }).fill(claim);
  await dialog.getByRole("textbox", { name: "Notes · optional" }).fill(notes);
  await dialog.getByRole("button", { name: /^Update/ }).click();

  await expect(page.getByText("Prop updated!", { exact: true })).toBeVisible();
  await expect(dialog).toBeHidden();
  await expect(page.getByRole("heading", { level: 1, name: claim })).toBeVisible();

  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name: claim })).toBeVisible();
  await expect(page.getByText(notes)).toBeVisible();
});
