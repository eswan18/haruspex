import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { PropWithOptions, VForecast } from "@/api/types.gen";
import {
  choiceOptions,
  forecasts as forecastFixtures,
  propWithOptions,
  props as propFixtures,
  vForecast,
} from "@/mocks/builders";
import { competitionMembersHandlers } from "@/mocks/competition-members";
import { forecastsHandlers } from "@/mocks/forecasts";
import { users } from "@/mocks/fixtures";
import { apiError, failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { propsHandlers } from "@/mocks/props";
import { renderApp } from "@/test/render";

import { formatDateTime } from "@/lib/time-utils";
import { getBrowserTimezone } from "@/hooks/getBrowserTimezone";

import { recorder } from "../test-support";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
});

/** Props served by E15 for these tests (competition 1, public and open). */
const binary = propWithOptions({ ...propFixtures.open, prop_id: 11 });
const oneOf = propWithOptions({
  ...propFixtures.open,
  prop_id: 41,
  prop_text: "Which colour wins the logo vote",
  prop_kind: "one_of",
  options: choiceOptions,
});
const anyOf = propWithOptions({
  ...propFixtures.open,
  prop_id: 42,
  prop_text: "Which of these will ship this year",
  prop_kind: "any_of",
  options: choiceOptions,
});
const closed = propWithOptions({
  ...propFixtures.open,
  prop_id: 16,
  prop_text: "The vote passes by a wide margin",
  competition_forecasts_close_date: new Date("2021-01-01T00:00:00Z"),
});
const elsewhere = propWithOptions({
  ...propFixtures.choice,
  prop_id: 13,
  prop_kind: "binary",
  competition_id: 2,
});
const all = [binary, oneOf, anyOf, closed, elsewhere];

const byId = (propId: number): PropWithOptions | null =>
  all.find((p) => p.prop_id === propId) ?? null;

/** The same prop and its forecasts once forecasting has closed. */
const past = { competition_forecasts_close_date: new Date("2021-01-01T00:00:00Z") };
const averaged = choiceOptions.map((o) => ({ ...o, community_average: 0.4 }));

/** The reader's own forecast on prop 11. */
const mine: VForecast = forecastFixtures.open;
const theirs = vForecast({
  forecast_id: 99,
  prop_id: 11,
  user_id: users.other.id,
  user_name: users.other.name,
  forecast: 0.2,
});

function world(options: {
  user?: typeof users.member;
  forecasts?: VForecast[];
  role?: "admin" | "forecaster" | null;
  byId?: (propId: number) => PropWithOptions | null;
} = {}) {
  return [
    ...sessionHandlers({ user: options.user ?? users.member }),
    ...competitionMembersHandlers({ role: options.role ?? null }),
    ...propsHandlers({ byId: options.byId ?? byId, user: options.user }),
    ...forecastsHandlers({ list: options.forecasts ?? [mine, theirs], user: options.user }),
  ];
}

async function setBinary(user: ReturnType<typeof userEvent.setup>, value: string) {
  await user.click(await screen.findByRole("button", { name: /^(—|\d+%)$/ }));
  const box = screen.getByLabelText("Your forecast, percent");
  await user.clear(box);
  await user.type(box, `${value}{Enter}`);
}

async function setOption(
  user: ReturnType<typeof userEvent.setup>,
  option: string,
  value: string,
) {
  const input = await screen.findByLabelText(`Your forecast for ${option}, percent`);
  await user.click(input);
  await user.clear(input);
  await user.type(input, `${value}{Enter}`);
}

describe("/competitions/[competitionId]/props/[propId]", () => {
  describe("reading", () => {
    it("renders the prop and the reader's forecast, and holds the field back while it is open", async () => {
      renderApp("/competitions/1/props/11", { handlers: world() });
      expect(
        await screen.findByRole("heading", { level: 1, name: "It will rain in Chicago on Friday" }),
      ).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "← 2026 Public Season" })).toHaveAttribute(
        "href",
        "/competitions/1",
      );
      expect(screen.getByText(formatDateTime(binary.competition_forecasts_close_date!, getBrowserTimezone()))).toBeVisible();
      // Mine is 70%. It must not be passed off as the field, nor counted.
      expect(screen.getByRole("button", { name: "70%" })).toBeInTheDocument();
      expect(
        screen.getByText("Everyone else’s forecasts show here once forecasting closes."),
      ).toBeInTheDocument();
      expect(screen.queryByText(/forecasters?\b/)).not.toBeInTheDocument();
      expect(screen.queryByText(/average/)).not.toBeInTheDocument();
      expect(screen.queryByText("Olu Other")).not.toBeInTheDocument();
    });

    it("renders the field once forecasting has closed", async () => {
      renderApp("/competitions/1/props/11", {
        handlers: world({
          byId: () => ({ ...binary, ...past }),
          forecasts: [{ ...mine, ...past }, { ...theirs, ...past }],
        }),
      });
      // Mine (70%) and Olu's (20%), average 45%.
      expect(await screen.findByText(/2 forecasters/)).toBeInTheDocument();
      expect(screen.getByText(/average 45%/)).toBeInTheDocument();
      expect(screen.getByText("Olu Other")).toBeInTheDocument();
      expect(screen.queryByText(/show here/)).not.toBeInTheDocument();
    });

    it("shows a site admin the field while the prop is open", async () => {
      renderApp("/competitions/1/props/11", { handlers: world({ user: users.admin }) });
      expect(await screen.findByText(/2 forecasters/)).toBeInTheDocument();
      expect(screen.getByText(/average 45%/)).toBeInTheDocument();
      expect(screen.queryByText(/show here/)).not.toBeInTheDocument();
    });

    it("holds it back from a competition admin", async () => {
      renderApp("/competitions/1/props/11", { handlers: world({ role: "admin" }) });
      expect(await screen.findByText(/forecasts show here once/)).toBeInTheDocument();
      expect(screen.queryByText("Olu Other")).not.toBeInTheDocument();
    });

    it("says the prop must be settled when it has no deadline", async () => {
      renderApp("/competitions/1/props/11", {
        handlers: world({ byId: () => ({ ...binary, competition_forecasts_close_date: null }) }),
      });
      expect(
        await screen.findByText("Everyone else’s forecasts show here once the prop is settled."),
      ).toBeInTheDocument();
    });

    it("holds a choice prop's average and count back, then shows them", async () => {
      const choice = { ...oneOf, options: averaged };
      const { unmount } = renderApp("/competitions/1/props/41", {
        handlers: world({ forecasts: [], byId: () => choice }),
      });
      expect(
        await screen.findByText("The field average shows here once forecasting closes."),
      ).toBeInTheDocument();
      expect(document.querySelectorAll(".mark.crowd")).toHaveLength(0);
      expect(screen.queryByText(/forecasters/)).not.toBeInTheDocument();
      unmount();

      renderApp("/competitions/1/props/41", {
        handlers: world({ forecasts: [], byId: () => ({ ...choice, ...past }) }),
      });
      expect(await screen.findByText("Field average")).toBeInTheDocument();
      expect(document.querySelectorAll(".mark.crowd")).toHaveLength(3);
      expect(screen.getByText(/0 forecasters/)).toBeInTheDocument();
    });

    it("an ordinary reader has no Edit or Resolve", async () => {
      renderApp("/competitions/1/props/11", { handlers: world() });
      await screen.findByRole("heading", { level: 1 });
      expect(screen.queryByRole("button", { name: "Edit prop" })).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Resolve" })).not.toBeInTheDocument();
    });

    it("a site admin has both", async () => {
      renderApp("/competitions/1/props/11", { handlers: world({ user: users.admin }) });
      expect(await screen.findByRole("button", { name: "Edit prop" })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Resolve" })).toBeInTheDocument();
    });

    it("a competition admin has both", async () => {
      renderApp("/competitions/1/props/11", { handlers: world({ role: "admin" }) });
      expect(await screen.findByRole("button", { name: "Edit prop" })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Resolve" })).toBeInTheDocument();
    });

    it("a closed prop cannot be forecast, and says so", async () => {
      renderApp("/competitions/1/props/16", { handlers: world({ forecasts: [] }) });
      await screen.findByRole("heading", { level: 1, name: closed.prop_text });
      expect(screen.getByText("You did not forecast this one before the deadline.")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "—" })).toBeDisabled();
    });

    it("lists a choice prop's options", async () => {
      renderApp("/competitions/1/props/41", { handlers: world({ forecasts: [] }) });
      await screen.findByRole("heading", { level: 1, name: oneOf.prop_text });
      for (const option of choiceOptions) {
        expect(screen.getByLabelText(`Your forecast for ${option.text}, percent`)).toBeInTheDocument();
      }
      expect(screen.getByText("Must total 100%")).toBeInTheDocument();
    });
  });

  describe("what the page refuses", () => {
    it("an id that is not a number is an Error sheet, before any request", async () => {
      renderApp("/competitions/1/props/abc", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Invalid prop ID 'abc'" });
      expect(sheet().code).toBe("Error");
    });

    it("a prop that does not exist is the 404 sheet", async () => {
      renderApp("/competitions/1/props/999", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Page not found" });
      expect(sheet().code).toBe("404");
    });

    it("a prop of another competition is the 404 sheet, whatever the reader may see", async () => {
      renderApp("/competitions/1/props/13", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Page not found" });
      expect(sheet().code).toBe("404");
    });

    it("a 403 on the prop is a Locked sheet", async () => {
      renderApp("/competitions/1/props/11", {
        handlers: [failEndpoint("get", "/props/11", 403, "UNAUTHORIZED", "Nope"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "Nope" });
      expect(sheet().code).toBe("Locked");
    });

    it("a 404 on the prop request is an Error sheet titled with the message", async () => {
      renderApp("/competitions/1/props/11", {
        handlers: [
          failEndpoint("get", "/props/11", 404, "NOT_FOUND", "Proposition not found"),
          ...world(),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Proposition not found" });
      expect(sheet().code).toBe("Error");
    });

    it("a 403 on the forecasts is a Locked sheet", async () => {
      renderApp("/competitions/1/props/11", {
        handlers: [failEndpoint("get", "/forecasts", 403, "UNAUTHORIZED", "No forecasts"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "No forecasts" });
      expect(sheet().code).toBe("Locked");
    });

    it("a 404 on the forecasts is an Error sheet", async () => {
      renderApp("/competitions/1/props/11", {
        handlers: [failEndpoint("get", "/forecasts", 404, "NOT_FOUND", "No forecasts here"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "No forecasts here" });
      expect(sheet().code).toBe("Error");
    });

    it("goes through the competition gate first (an upcoming season is not available)", async () => {
      renderApp("/competitions/3/props/11", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Competition Not Available" });
    });

    it("a private competition the reader is not in is refused", async () => {
      renderApp("/competitions/2/props/13", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Private Competition" });
    });
  });

  describe("making and changing a forecast", () => {
    it("creates a binary forecast: POST /forecasts then 'Forecast recorded'", async () => {
      const create = recorder("post", "/forecasts", { id: 300 });
      renderApp("/competitions/1/props/11", {
        handlers: [create.handler, ...world({ forecasts: [theirs] })],
      });
      const user = userEvent.setup();
      await setBinary(user, "65");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast recorded")).toBeInTheDocument();
      expect(create.calls).toEqual([
        {
          method: "POST",
          path: "/forecasts",
          body: { prop_id: 11, forecast: 0.65 },
          contentType: "application/json",
        },
      ]);
    });

    it("updates a binary forecast: PATCH /forecasts/{id} then 'Forecast updated'", async () => {
      const update = recorder("patch", "/forecasts/21");
      renderApp("/competitions/1/props/11", { handlers: [update.handler, ...world()] });
      const user = userEvent.setup();
      await setBinary(user, "35");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast updated")).toBeInTheDocument();
      expect(update.calls).toMatchObject([
        { method: "PATCH", path: "/forecasts/21", body: { forecast: 0.35 } },
      ]);
    });

    it("Cancel puts the saved value back without a request", async () => {
      const update = recorder("patch", "/forecasts/21");
      renderApp("/competitions/1/props/11", { handlers: [update.handler, ...world()] });
      const user = userEvent.setup();
      await setBinary(user, "35");
      await user.click(screen.getByRole("button", { name: "Cancel" }));
      expect(await screen.findByRole("button", { name: "70%" })).toBeInTheDocument();
      expect(update.calls).toEqual([]);
    });

    it("shows the API's message when a binary forecast is refused", async () => {
      const create = recorder("post", "/forecasts", () =>
        apiError(400, "VALIDATION_ERROR", "Forecast must be between 0 and 1"),
      );
      renderApp("/competitions/1/props/11", {
        handlers: [create.handler, ...world({ forecasts: [theirs] })],
      });
      const user = userEvent.setup();
      await setBinary(user, "65");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast must be between 0 and 1")).toBeInTheDocument();
      expect(screen.queryByText("Forecast recorded")).not.toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();
    });

    it("saves a pick-one forecast: PUT /props/{id}/choice-forecast then 'Forecast saved!'", async () => {
      const save = recorder("put", "/props/41/choice-forecast", { id: 301 });
      renderApp("/competitions/1/props/41", {
        handlers: [save.handler, ...world({ forecasts: [] })],
      });
      const user = userEvent.setup();
      await setOption(user, "Red", "60");
      await setOption(user, "Green", "30");
      await setOption(user, "Blue", "10");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast saved!")).toBeInTheDocument();
      expect(save.calls).toMatchObject([
        {
          method: "PUT",
          path: "/props/41/choice-forecast",
          body: {
            probabilities: [
              { option_id: 101, probability: 0.6 },
              { option_id: 102, probability: 0.3 },
              { option_id: 103, probability: 0.1 },
            ],
          },
        },
      ]);
    });

    it("will not save a pick-one forecast that does not total 100%", async () => {
      const save = recorder("put", "/props/41/choice-forecast", { id: 301 });
      renderApp("/competitions/1/props/41", {
        handlers: [save.handler, ...world({ forecasts: [] })],
      });
      const user = userEvent.setup();
      await setOption(user, "Red", "60");
      await setOption(user, "Green", "30");
      await setOption(user, "Blue", "5");
      expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
      expect(save.calls).toEqual([]);
    });

    it("saves a pick-any forecast, each option on its own", async () => {
      const save = recorder("put", "/props/42/choice-forecast", { id: 302 });
      renderApp("/competitions/1/props/42", {
        handlers: [save.handler, ...world({ forecasts: [] })],
      });
      const user = userEvent.setup();
      await setOption(user, "Red", "90");
      await setOption(user, "Green", "80");
      await setOption(user, "Blue", "15");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast saved!")).toBeInTheDocument();
      expect(save.calls).toMatchObject([
        {
          body: {
            probabilities: [
              { option_id: 101, probability: 0.9 },
              { option_id: 102, probability: 0.8 },
              { option_id: 103, probability: 0.15 },
            ],
          },
        },
      ]);
    });

    it("shows the API's message when a choice forecast is refused", async () => {
      const save = recorder("put", "/props/42/choice-forecast", () =>
        apiError(400, "VALIDATION_ERROR", "Forecast could not be saved"),
      );
      renderApp("/competitions/1/props/42", {
        handlers: [save.handler, ...world({ forecasts: [] })],
      });
      const user = userEvent.setup();
      await setOption(user, "Red", "90");
      await setOption(user, "Green", "80");
      await setOption(user, "Blue", "15");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast could not be saved")).toBeInTheDocument();
    });

    it("refetches what the sheet shows after a save", async () => {
      // The prop page keeps no copy of its own: after the PATCH the forecasts
      // are asked for again, so a changed field average appears. A site admin
      // makes the change: they alone see the average of an open prop.
      const own = { ...mine, user_id: users.admin.id };
      let updated = false;
      const { http, HttpResponse } = await import("msw");
      const { apiPath, noContent } = await import("@/mocks/handlers");
      renderApp("/competitions/1/props/11", {
        handlers: [
          http.patch(apiPath("/forecasts/21"), () => {
            updated = true;
            return noContent();
          }),
          http.get(apiPath("/forecasts"), () =>
            HttpResponse.json(updated ? [{ ...own, forecast: 0.35 }] : [own]),
          ),
          ...world({ user: users.admin }),
        ],
      });
      const user = userEvent.setup();
      await setBinary(user, "35");
      await user.click(screen.getByRole("button", { name: "Save" }));
      await screen.findByText("Forecast updated");
      await waitFor(() => expect(screen.getByText(/average 35%/)).toBeInTheDocument());
      expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
    });
  });

  describe("editing", () => {
    it("PATCHes the prop, then says 'Prop updated!'", async () => {
      const patch = recorder("patch", "/props/11");
      renderApp("/competitions/1/props/11", {
        handlers: [patch.handler, ...world({ user: users.admin })],
      });
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: "Edit prop" }));
      const dialog = within(await screen.findByRole("dialog"));
      const claim = dialog.getByLabelText("The claim");
      await user.clear(claim);
      await user.type(claim, "It will pour in Chicago on Friday");
      await user.click(dialog.getByRole("button", { name: /^Update/ }));
      expect(await screen.findByText("Prop updated!")).toBeInTheDocument();
      expect(patch.calls).toMatchObject([
        { method: "PATCH", path: "/props/11", body: { text: "It will pour in Chicago on Friday", notes: null } },
      ]);
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    });

    it("shows a validation error from the API inside the dialog", async () => {
      const patch = recorder("patch", "/props/11", () =>
        apiError(400, "VALIDATION_ERROR", "Proposition text must be at least 8 characters long"),
      );
      renderApp("/competitions/1/props/11", {
        handlers: [patch.handler, ...world({ user: users.admin })],
      });
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: "Edit prop" }));
      const dialog = within(await screen.findByRole("dialog"));
      await user.type(dialog.getByLabelText("The claim"), " today");
      await user.click(dialog.getByRole("button", { name: /^Update/ }));
      expect(
        (await dialog.findAllByText("Proposition text must be at least 8 characters long")).length,
      ).toBeGreaterThan(0);
      expect(screen.getByRole("dialog")).toBeInTheDocument();
    });
  });

  describe("resolving, voiding and unresolving", () => {
    const openResolve = async (user: ReturnType<typeof userEvent.setup>) => {
      await user.click(await screen.findByRole("button", { name: "Resolve" }));
      return within(await screen.findByRole("dialog"));
    };

    it("resolves a binary prop true: PUT /props/{id}/resolution then 'Resolution updated!'", async () => {
      const put = recorder("put", "/props/11/resolution");
      renderApp("/competitions/1/props/11", {
        handlers: [put.handler, ...world({ user: users.admin })],
      });
      const user = userEvent.setup();
      const dialog = await openResolve(user);
      await user.click(dialog.getByRole("radio", { name: "True" }));
      await user.click(dialog.getByRole("button", { name: /^Resolve/ }));
      expect(await screen.findByText("Resolution updated!")).toBeInTheDocument();
      expect(put.calls).toEqual([
        {
          method: "PUT",
          path: "/props/11/resolution",
          body: { resolution: true, overwrite: true },
          contentType: "application/json",
        },
      ]);
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    });

    it("resolves false, with notes", async () => {
      const put = recorder("put", "/props/11/resolution");
      renderApp("/competitions/1/props/11", {
        handlers: [put.handler, ...world({ role: "admin" })],
      });
      const user = userEvent.setup();
      const dialog = await openResolve(user);
      await user.click(dialog.getByRole("radio", { name: "False" }));
      await user.type(dialog.getByLabelText(/Notes/), "It stayed dry.");
      await user.click(dialog.getByRole("button", { name: /^Resolve/ }));
      await screen.findByText("Resolution updated!");
      expect(put.calls).toMatchObject([
        { body: { resolution: false, notes: "It stayed dry.", overwrite: true } },
      ]);
    });

    it("voids a prop: the request says voided and carries no resolution", async () => {
      const put = recorder("put", "/props/11/resolution");
      renderApp("/competitions/1/props/11", {
        handlers: [put.handler, ...world({ user: users.admin })],
      });
      const user = userEvent.setup();
      const dialog = await openResolve(user);
      await user.click(dialog.getByRole("radio", { name: "Void" }));
      await user.click(dialog.getByRole("button", { name: /^Void/ }));
      expect(await screen.findByText("Resolution updated!")).toBeInTheDocument();
      expect(put.calls).toEqual([
        {
          method: "PUT",
          path: "/props/11/resolution",
          body: { voided: true, overwrite: true },
          contentType: "application/json",
        },
      ]);
    });

    it("resolves a pick-one prop with its winner as per-option outcomes", async () => {
      const put = recorder("put", "/props/41/resolution");
      renderApp("/competitions/1/props/41", {
        handlers: [put.handler, ...world({ user: users.admin, forecasts: [] })],
      });
      const user = userEvent.setup();
      const dialog = await openResolve(user);
      // A choice prop opens on "Unresolved"; say it was resolved.
      await user.click(dialog.getByRole("radio", { name: "Resolved" }));
      // A winner is required before it can be sent.
      expect(dialog.getByRole("button", { name: /^Resolve/ })).toBeDisabled();
      await user.click(dialog.getByRole("radio", { name: "Green" }));
      await user.click(dialog.getByRole("button", { name: /^Resolve/ }));
      await screen.findByText("Resolution updated!");
      expect(put.calls).toMatchObject([
        {
          body: {
            outcomes: [
              { option_id: 101, outcome: false },
              { option_id: 102, outcome: true },
              { option_id: 103, outcome: false },
            ],
            overwrite: true,
          },
        },
      ]);
      expect((put.calls[0].body as Record<string, unknown>).resolution).toBeUndefined();
    });

    it("resolves a pick-any prop with any number of winners", async () => {
      const put = recorder("put", "/props/42/resolution");
      renderApp("/competitions/1/props/42", {
        handlers: [put.handler, ...world({ user: users.admin, forecasts: [] })],
      });
      const user = userEvent.setup();
      const dialog = await openResolve(user);
      await user.click(dialog.getByRole("radio", { name: "Resolved" }));
      await user.click(dialog.getByRole("checkbox", { name: "Red" }));
      await user.click(dialog.getByRole("checkbox", { name: "Blue" }));
      await user.click(dialog.getByRole("button", { name: /^Resolve/ }));
      await screen.findByText("Resolution updated!");
      expect(put.calls).toMatchObject([
        {
          body: {
            outcomes: [
              { option_id: 101, outcome: true },
              { option_id: 102, outcome: false },
              { option_id: 103, outcome: true },
            ],
          },
        },
      ]);
    });

    it("voids a choice prop", async () => {
      const put = recorder("put", "/props/42/resolution");
      renderApp("/competitions/1/props/42", {
        handlers: [put.handler, ...world({ user: users.admin, forecasts: [] })],
      });
      const user = userEvent.setup();
      const dialog = await openResolve(user);
      await user.click(dialog.getByRole("radio", { name: "Void" }));
      await user.click(dialog.getByRole("button", { name: /^Void/ }));
      await screen.findByText("Resolution updated!");
      expect(put.calls).toMatchObject([{ body: { voided: true, overwrite: true } }]);
    });

    it("unresolves a resolved prop: DELETE /props/{id}/resolution then 'Prop unresolved!'", async () => {
      const resolvedBinary = propWithOptions({
        ...propFixtures.resolved,
        prop_id: 12,
        competition_forecasts_close_date: new Date("2999-01-01T00:00:00Z"),
        resolution_voided: false,
      });
      const del = recorder("delete", "/props/12/resolution");
      renderApp("/competitions/1/props/12", {
        handlers: [
          del.handler,
          ...sessionHandlers({ user: users.admin }),
          ...competitionMembersHandlers({ role: null }),
          ...propsHandlers({ byId: (id) => (id === 12 ? resolvedBinary : null) }),
          ...forecastsHandlers({ list: [] }),
        ],
      });
      const user = userEvent.setup();
      const dialog = await openResolve(user);
      expect(dialog.getByRole("radio", { name: "True" })).toBeChecked();
      await user.click(dialog.getByRole("radio", { name: "Unresolved" }));
      await user.click(dialog.getByRole("button", { name: /^Unresolve/ }));
      expect(await screen.findByText("Prop unresolved!")).toBeInTheDocument();
      expect(del.calls).toMatchObject([
        { method: "DELETE", path: "/props/12/resolution", contentType: "application/json" },
      ]);
    });

    it("shows a refusal from the API inside the dialog, and keeps it open", async () => {
      const put = recorder("put", "/props/11/resolution", () =>
        apiError(403, "UNAUTHORIZED", "You can't resolve this prop"),
      );
      renderApp("/competitions/1/props/11", {
        handlers: [put.handler, ...world({ user: users.admin })],
      });
      const user = userEvent.setup();
      const dialog = await openResolve(user);
      await user.click(dialog.getByRole("radio", { name: "True" }));
      await user.click(dialog.getByRole("button", { name: /^Resolve/ }));
      expect((await dialog.findAllByText("You can't resolve this prop")).length).toBeGreaterThan(0);
      expect(screen.queryByText("Resolution updated!")).not.toBeInTheDocument();
      expect(screen.getByRole("dialog")).toBeInTheDocument();
    });

    it("shows a validation error from the API inside the dialog", async () => {
      const put = recorder("put", "/props/41/resolution", () =>
        apiError(400, "VALIDATION_ERROR", "A pick-one prop must resolve with exactly one option true"),
      );
      renderApp("/competitions/1/props/41", {
        handlers: [put.handler, ...world({ user: users.admin, forecasts: [] })],
      });
      const user = userEvent.setup();
      const dialog = await openResolve(user);
      await user.click(dialog.getByRole("radio", { name: "Resolved" }));
      await user.click(dialog.getByRole("radio", { name: "Red" }));
      await user.click(dialog.getByRole("button", { name: /^Resolve/ }));
      expect(
        (await dialog.findAllByText("A pick-one prop must resolve with exactly one option true")).length,
      ).toBeGreaterThan(0);
    });
  });
});
