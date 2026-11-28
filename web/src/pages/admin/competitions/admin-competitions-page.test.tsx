import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { competitions as fixture, users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { competitionsHandlers } from "@/mocks/competitions";
import { propsHandlers } from "@/mocks/props";
import { renderApp } from "@/test/render";

import { recorder } from "../../competitions/competition/test-support";
import { pinNow, restoreNow } from "../../competitions/competition/props/new-prop-test-support";

type User = ReturnType<typeof userEvent.setup>;

const admin = () => sessionHandlers({ user: users.admin });

beforeEach(pinNow);
afterEach(restoreNow);

const rowOf = (name: string) =>
  screen.getByRole("link", { name }).closest(".comp") as HTMLElement;

/** The first still-empty date picker: open it, go `monthsAhead` on from June 2026, click the day. */
async function pickNext(user: User, day: string, monthsAhead = 0, month = "June") {
  await user.click(screen.getAllByRole("button", { name: "No date set" })[0]);
  for (let i = 0; i < monthsAhead; i++) {
    await user.click(await screen.findByRole("button", { name: /next month/i }));
  }
  await user.click(
    await screen.findByRole("button", { name: new RegExp(`${month} ${day}(st|nd|rd|th), 2026`) }),
  );
}

async function fillPublic(user: User, name: string) {
  await user.type(screen.getByLabelText("Name"), name);
  await pickNext(user, "1");
  await pickNext(user, "20");
  await pickNext(user, "5", 1, "July");
}

describe("/admin/competitions", () => {
  it("renders every competition with its props and resolved counts", async () => {
    renderApp("/admin/competitions", { handlers: admin() });
    expect(await screen.findByRole("heading", { level: 1, name: "Competitions" })).toBeInTheDocument();
    expect(screen.getByText("All competitions")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Admin" })).toHaveAttribute("href", "/admin");
    expect(screen.getByRole("button", { name: "+ New competition" })).toBeInTheDocument();

    const open = within(rowOf("2026 Public Season"));
    expect(open.getByRole("link", { name: "2026 Public Season" })).toHaveAttribute("href", "/competitions/1");
    // Two props in competition 1, one of them resolved.
    const counts = rowOf("2026 Public Season").querySelectorAll(".cell.n");
    expect([...counts].map((c) => c.textContent)).toEqual(["2", "1"]);

    const priv = within(rowOf("Office Pool"));
    expect(priv.getByText("private")).toBeInTheDocument();
    expect(priv.getByText("Per-prop")).toBeInTheDocument();
    expect(rowOf("Office Pool").getAttribute("title") ?? rowOf("Office Pool").querySelector(".due")?.getAttribute("title")).toBe(
      "Private competition with per-prop deadlines",
    );
    const future = rowOf("2999 Future Season").querySelectorAll(".cell.n");
    expect([...future].map((c) => c.textContent)).toEqual(["0", "0"]);
  });

  it("shows the loading sheet first", async () => {
    renderApp("/admin/competitions", { handlers: admin() });
    expect(await screen.findByLabelText("Loading competitions")).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Competitions" });
  });

  it("says there are none when there are none", async () => {
    renderApp("/admin/competitions", {
      handlers: [...competitionsHandlers({ list: [] }), ...admin().filter((h) => !String(h.info.path).endsWith("/competitions"))],
    });
    expect(await screen.findByText("No competitions yet.")).toBeInTheDocument();
    expect(screen.queryByText("Props")).not.toBeInTheDocument();
  });

  it("prints an error sheet when the props cannot be read", async () => {
    renderApp("/admin/competitions", {
      handlers: [failEndpoint("get", "/props", 500, "DATABASE_ERROR", "Failed to fetch props"), ...admin()],
    });
    expect(await screen.findByText("Failed to fetch props")).toBeInTheDocument();
  });

  it("shows the schedule of a public season on its dates", async () => {
    renderApp("/admin/competitions", { handlers: admin() });
    await screen.findByRole("heading", { level: 1, name: "Competitions" });
    const due = rowOf("2026 Public Season").querySelector(".due") as HTMLElement;
    expect(due.title).toMatch(/^Forecasts open: .*\nForecasts close: .*\nEnds: /);
  });

  describe("creating", () => {
    it("creates a public competition with three dates", async () => {
      const user = userEvent.setup();
      const post = recorder("post", "/competitions");
      renderApp("/admin/competitions", { handlers: [post.handler, ...admin()] });
      await user.click(await screen.findByRole("button", { name: "+ New competition" }));
      const dialog = await screen.findByRole("dialog");
      expect(within(dialog).getByText("Create new competition")).toBeInTheDocument();
      expect(within(dialog).getByRole("radio", { name: /Public/ })).toBeChecked();
      await fillPublic(user, "2027 Open Season");
      await user.click(screen.getByRole("button", { name: /Create competition/ }));
      expect(await screen.findByText("Competition Created!")).toBeInTheDocument();
      // The picker (unchanged from the old app) hands back the chosen UTC
      // day at a fixed hour of its own, so only the day is pinned here.
      const body = post.calls[0].body as Record<string, unknown>;
      expect(post.calls[0].path).toBe("/competitions");
      expect(body).toMatchObject({ name: "2027 Open Season", is_private: false });
      expect(body.forecasts_open_date).toMatch(/^2026-06-01T/);
      expect(body.forecasts_close_date).toMatch(/^2026-06-20T/);
      expect(body.end_date).toMatch(/^2026-07-05T/);
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    });

    it("creates a private competition: no date pickers, dates sent as explicit null", async () => {
      const user = userEvent.setup();
      const post = recorder("post", "/competitions");
      renderApp("/admin/competitions", { handlers: [post.handler, ...admin()] });
      await user.click(await screen.findByRole("button", { name: "+ New competition" }));
      await user.type(await screen.findByLabelText("Name"), "Friends and family");
      await user.click(screen.getByRole("radio", { name: /Private/ }));
      expect(screen.queryByText("Forecasts open")).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "No date set" })).not.toBeInTheDocument();
      await user.click(screen.getByRole("button", { name: /Create competition/ }));
      expect(await screen.findByText("Competition Created!")).toBeInTheDocument();
      expect(post.calls[0].body).toEqual({
        name: "Friends and family",
        is_private: true,
        forecasts_open_date: null,
        forecasts_close_date: null,
        end_date: null,
      });
    });

    it("refuses a short name and missing dates with the old messages, sending nothing", async () => {
      const user = userEvent.setup();
      const post = recorder("post", "/competitions");
      renderApp("/admin/competitions", { handlers: [post.handler, ...admin()] });
      await user.click(await screen.findByRole("button", { name: "+ New competition" }));
      await user.type(await screen.findByLabelText("Name"), "short");
      await user.click(screen.getByRole("button", { name: /Create competition/ }));
      expect(await screen.findByText("Open date is required for public competitions")).toBeInTheDocument();
      expect(screen.getByText("Close date is required for public competitions")).toBeInTheDocument();
      expect(screen.getByText("End date is required for public competitions")).toBeInTheDocument();
      expect(document.querySelector(".field.bad")).not.toBeNull();
      expect(post.calls).toHaveLength(0);
    });

    it("refuses dates out of order", async () => {
      const user = userEvent.setup();
      const post = recorder("post", "/competitions");
      renderApp("/admin/competitions", { handlers: [post.handler, ...admin()] });
      await user.click(await screen.findByRole("button", { name: "+ New competition" }));
      await user.type(await screen.findByLabelText("Name"), "2027 Open Season");
      await pickNext(user, "20");
      await pickNext(user, "1");
      await pickNext(user, "5", 1, "July");
      await user.click(screen.getByRole("button", { name: /Create competition/ }));
      expect(await screen.findByText("Open date must be before close date")).toBeInTheDocument();
      expect(screen.getByText("Close date must be after open date")).toBeInTheDocument();
      expect(post.calls).toHaveLength(0);
    });

    it("shows the API's refusal under the form and keeps the dialog open", async () => {
      const user = userEvent.setup();
      renderApp("/admin/competitions", {
        handlers: [
          failEndpoint("post", "/competitions", 403, "UNAUTHORIZED", "Only admins can create competitions"),
          ...admin(),
        ],
      });
      await user.click(await screen.findByRole("button", { name: "+ New competition" }));
      await user.type(await screen.findByLabelText("Name"), "Friends and family");
      await user.click(screen.getByRole("radio", { name: /Private/ }));
      await user.click(screen.getByRole("button", { name: /Create competition/ }));
      const dialog = screen.getByRole("dialog");
      expect(await within(dialog).findByText("Only admins can create competitions")).toBeInTheDocument();
    });
  });

  describe("editing", () => {
    it("edits a public competition: prefilled, no visibility choice, PATCH without is_private", async () => {
      const user = userEvent.setup();
      const patch = recorder("patch", "/competitions/:id");
      renderApp("/admin/competitions", { handlers: [patch.handler, ...admin()] });
      await screen.findByRole("heading", { level: 1, name: "Competitions" });
      await user.click(screen.getByRole("button", { name: "Manage 2026 Public Season" }));
      await user.click(await screen.findByRole("menuitem", { name: "Edit competition" }));
      const dialog = await screen.findByRole("dialog");
      expect(within(dialog).getByText("Edit competition")).toBeInTheDocument();
      expect(within(dialog).getByLabelText("Name")).toHaveValue("2026 Public Season");
      expect(within(dialog).queryByRole("radio")).not.toBeInTheDocument();
      expect(within(dialog).getByText("1 Jan 2020")).toBeInTheDocument();
      await user.clear(within(dialog).getByLabelText("Name"));
      await user.type(within(dialog).getByLabelText("Name"), "2026 Renamed Season");
      await user.click(within(dialog).getByRole("button", { name: /Save changes/ }));
      expect(await screen.findByText("Competition Updated!")).toBeInTheDocument();
      expect(patch.calls[0].path).toBe("/competitions/1");
      expect(patch.calls[0].body).toMatchObject({
        name: "2026 Renamed Season",
        forecasts_open_date: "2020-01-01T00:00:00.000Z",
      });
      expect(patch.calls[0].body).not.toHaveProperty("is_private");
    });

    it("edits a private competition with null dates", async () => {
      const user = userEvent.setup();
      const patch = recorder("patch", "/competitions/:id");
      renderApp("/admin/competitions", { handlers: [patch.handler, ...admin()] });
      await screen.findByRole("heading", { level: 1, name: "Competitions" });
      await user.click(screen.getByRole("button", { name: "Manage Office Pool" }));
      await user.click(await screen.findByRole("menuitem", { name: "Edit competition" }));
      const dialog = await screen.findByRole("dialog");
      expect(within(dialog).queryByRole("button", { name: "No date set" })).not.toBeInTheDocument();
      await user.clear(within(dialog).getByLabelText("Name"));
      await user.type(within(dialog).getByLabelText("Name"), "Office Pool 2027");
      await user.click(within(dialog).getByRole("button", { name: /Save changes/ }));
      expect(await screen.findByText("Competition Updated!")).toBeInTheDocument();
      expect(patch.calls[0].body).toEqual({
        name: "Office Pool 2027",
        forecasts_open_date: null,
        forecasts_close_date: null,
        end_date: null,
      });
    });

    it("shows the API's date refusal in the dialog", async () => {
      const user = userEvent.setup();
      renderApp("/admin/competitions", {
        handlers: [
          failEndpoint("patch", "/competitions/:id", 500, "DATABASE_ERROR", "Failed to update competition"),
          ...admin(),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Competitions" });
      await user.click(screen.getByRole("button", { name: "Manage Office Pool" }));
      await user.click(await screen.findByRole("menuitem", { name: "Edit competition" }));
      await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /Save changes/ }));
      // Once as the toast, once under the form.
      await waitFor(() =>
        expect(screen.getAllByText("Failed to update competition")).toHaveLength(2),
      );
    });

    it("links the menu to forecast stats", async () => {
      const user = userEvent.setup();
      renderApp("/admin/competitions", { handlers: admin() });
      await screen.findByRole("heading", { level: 1, name: "Competitions" });
      await user.click(screen.getByRole("button", { name: "Manage 2026 Public Season" }));
      expect(await screen.findByRole("menuitem", { name: "Forecast stats" })).toHaveAttribute(
        "href",
        "/competitions/1/forecast-stats",
      );
    });
  });

  describe("deleting", () => {
    it("explains that a competition with props cannot be deleted, and offers only Close", async () => {
      const user = userEvent.setup();
      renderApp("/admin/competitions", { handlers: admin() });
      await screen.findByRole("heading", { level: 1, name: "Competitions" });
      await user.click(screen.getByRole("button", { name: "Manage 2026 Public Season" }));
      await user.click(await screen.findByRole("menuitem", { name: "Delete competition" }));
      const dialog = await screen.findByRole("alertdialog");
      expect(within(dialog).getByText("Delete 2026 Public Season?")).toBeInTheDocument();
      expect(dialog).toHaveTextContent(
        "It still holds 2 props. Delete or move them first — deleting the competition would take every forecast and score with it.",
      );
      expect(within(dialog).queryByRole("button", { name: "Hard delete" })).not.toBeInTheDocument();
      await user.click(within(dialog).getByRole("button", { name: "Close" }));
      await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    });

    it("says it for one prop, singular", async () => {
      const user = userEvent.setup();
      renderApp("/admin/competitions", { handlers: admin() });
      await screen.findByRole("heading", { level: 1, name: "Competitions" });
      await user.click(screen.getByRole("button", { name: "Manage Office Pool" }));
      await user.click(await screen.findByRole("menuitem", { name: "Delete competition" }));
      expect(await screen.findByRole("alertdialog")).toHaveTextContent(
        "It still holds 1 prop. Delete or move it first",
      );
    });

    it("deletes an empty competition after confirmation", async () => {
      const user = userEvent.setup();
      const del = recorder("delete", "/competitions/:id");
      renderApp("/admin/competitions", { handlers: [del.handler, ...admin()] });
      await screen.findByRole("heading", { level: 1, name: "Competitions" });
      await user.click(screen.getByRole("button", { name: "Manage 2999 Future Season" }));
      await user.click(await screen.findByRole("menuitem", { name: "Delete competition" }));
      const dialog = await screen.findByRole("alertdialog");
      expect(dialog).toHaveTextContent(
        "It holds no props, so nothing else goes with it except its membership list. This cannot be undone.",
      );
      await user.click(within(dialog).getByRole("button", { name: "Hard delete" }));
      expect(await screen.findByText("Competition deleted")).toBeInTheDocument();
      expect(del.calls[0].path).toBe("/competitions/3");
      await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    });

    it("shows the API's refusal inside the dialog and leaves it open", async () => {
      const user = userEvent.setup();
      renderApp("/admin/competitions", {
        handlers: [
          failEndpoint(
            "delete",
            "/competitions/:id",
            400,
            "VALIDATION_ERROR",
            "This competition still has 2 props. Delete or move them first.",
          ),
          // The page counted none (a stale list), the API knows better.
          ...propsHandlers({ list: [] }),
          ...admin(),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Competitions" });
      await user.click(screen.getByRole("button", { name: "Manage 2026 Public Season" }));
      await user.click(await screen.findByRole("menuitem", { name: "Delete competition" }));
      const dialog = await screen.findByRole("alertdialog");
      await user.click(within(dialog).getByRole("button", { name: "Hard delete" }));
      expect(
        await within(dialog).findByText("This competition still has 2 props. Delete or move them first."),
      ).toBeInTheDocument();
      expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    });
  });

  it("keeps fixture ids in step with the expectations above", () => {
    expect([fixture.open.id, fixture.private.id, fixture.upcoming.id]).toEqual([1, 2, 3]);
  });
});
