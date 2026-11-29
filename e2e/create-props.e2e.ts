import { test, expect } from "./support/fixtures";
import { STATE, readSeed } from "./support/harness";
import { dayAhead, pickDate, shortDate } from "./support/ui";

// The reader is the admin of this private competition (and nothing more: not
// a site admin), which is what lets them write its props.
test.use({ storageState: STATE.user, timezoneId: "UTC" });

const seed = readSeed();
const competition = seed.readerAdminCompetition;
const base = `/competitions/${competition.id}`;

const KINDS = [
  { value: "binary", label: "Yes / No", options: [] as string[] },
  { value: "one_of", label: "Pick one", options: ["Alpha", "Beta", "Gamma"] },
  { value: "any_of", label: "Any that apply", options: ["Wind", "Hail"] },
] as const;

for (const kind of KINDS) {
  test(`a competition admin creates a ${kind.value} prop with its deadlines, and it survives a reload`, async ({
    page,
  }) => {
    const claim = `E2E created ${kind.value} prop in a private competition`;
    const notes = `Settled by the ${kind.value} rule.`;
    const forecastsDue = new Date(dayAhead(1, 15).getTime() + 12 * 3600_000);
    const resolves = new Date(dayAhead(2, 20).getTime() + 12 * 3600_000);

    await page.goto(`${base}/props/new`);
    await expect(
      page.getByRole("heading", { level: 2, name: /^New prop/ }),
    ).toBeVisible();
    await page.getByRole("textbox", { name: "The claim" }).fill(claim);
    await page.getByRole("combobox", { name: "Kind" }).selectOption(kind.value);
    if (kind.options.length > 0) {
      for (const [index, option] of kind.options.entries()) {
        const field = page.getByRole("textbox", { name: `Option ${index + 1}` });
        if (!(await field.isVisible())) {
          await page.getByRole("button", { name: "+ Add option" }).click();
        }
        await field.fill(option);
      }
    }
    await page.getByRole("textbox", { name: "Notes · optional" }).fill(notes);
    await pickDate(page, page.getByRole("button", { name: "When forecasts close" }), forecastsDue);
    await pickDate(page, page.getByRole("button", { name: "When it settles" }), resolves);
    // The binary one leaves "Email the members" ticked: with no Pub/Sub here
    // the notification fails to publish, and creating the prop must not.
    if (kind.value !== "binary") {
      await page.getByRole("checkbox", { name: /Email the members/ }).uncheck();
    }
    await page.getByRole("button", { name: /Create prop/ }).click();

    await expect(page.getByText("Prop created", { exact: true })).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`${base}$`));

    // Found where a member would find it, then opened.
    await page.goto(`${base}/props/open`);
    await page.getByRole("button", { name: "All", exact: true }).click();
    await page.getByRole("link", { name: claim }).click();
    const checkProp = async () => {
      await expect(page.getByRole("heading", { level: 1, name: claim })).toBeVisible();
      await expect(page.getByText(notes)).toBeVisible();
      await expect(
        page.getByText(`Forecasts due ${shortDate(forecastsDue)}`),
      ).toBeVisible();
      await expect(page.getByText(`Resolves ${shortDate(resolves)}`)).toBeVisible();
      for (const option of kind.options) {
        await expect(
          page.getByRole("textbox", { name: `Your forecast for ${option}, percent` }),
        ).toBeVisible();
      }
      if (kind.options.length === 0) {
        await expect(
          page.getByRole("slider", { name: "Your forecast" }),
        ).toBeVisible();
      }
    };
    await checkProp();
    await page.reload();
    await checkProp();
  });
}
