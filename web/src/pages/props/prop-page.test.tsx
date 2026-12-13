import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { PropWithOptions, VForecast } from "@/api/types.gen";
import {
  choiceOptions,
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

import { recorder } from "../competitions/competition/test-support";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
});

/** The member's own personal prop (id 14), someone else's (24), a competition's (11), a choice one (43). */
const personal = propWithOptions({ ...propFixtures.personal });
const othersPersonal = propWithOptions({
  ...propFixtures.personal,
  prop_id: 24,
  prop_text: "Olu will finish the draft",
  prop_user_id: users.other.id,
  prop_created_by_user_id: users.other.id,
});
const inCompetition = propWithOptions({ ...propFixtures.open, prop_id: 11 });
const personalChoice = propWithOptions({
  ...propFixtures.personal,
  prop_id: 43,
  prop_text: "Where do we eat on Friday",
  prop_kind: "any_of",
  options: choiceOptions,
});
const all = [personal, othersPersonal, inCompetition, personalChoice];
const byId = (id: number): PropWithOptions | null => all.find((p) => p.prop_id === id) ?? null;

const myForecast: VForecast = vForecast({
  forecast_id: 61,
  prop_id: 14,
  forecast: 0.4,
  competition_id: null,
});

function world(options: {
  user?: typeof users.member;
  forecasts?: VForecast[];
  role?: "admin" | "forecaster" | null;
} = {}) {
  return [
    ...sessionHandlers({ user: options.user ?? users.member }),
    ...competitionMembersHandlers({ role: options.role ?? null }),
    ...propsHandlers({ byId, user: options.user }),
    ...forecastsHandlers({ list: options.forecasts ?? [myForecast], user: options.user }),
  ];
}

describe("/props/[propId]", () => {
  describe("reading", () => {
    it("renders a personal prop with a way back to the reader's list", async () => {
      renderApp("/props/14", { handlers: world() });
      expect(
        await screen.findByRole("heading", { level: 1, name: "I will finish the draft this month" }),
      ).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "← Your props" })).toHaveAttribute("href", "/props");
      expect(screen.getByRole("button", { name: "40%" })).toBeInTheDocument();
    });

    it("shows the field of one's own open prop: nobody else forecasts it", async () => {
      renderApp("/props/14", { handlers: world() });
      expect(await screen.findByText(/1 forecaster · average 40%/)).toBeInTheDocument();
    });

    it("holds the field of an open competition prop back", async () => {
      const forecasts = [users.member, users.other].map((u) =>
        vForecast({ forecast_id: 70 + u.id, prop_id: 11, user_id: u.id, user_name: u.name }),
      );
      renderApp("/props/11", { handlers: world({ forecasts }) });
      expect(
        await screen.findByText("Everyone else’s forecasts show here once forecasting closes."),
      ).toBeInTheDocument();
      expect(screen.queryByText(/average/)).not.toBeInTheDocument();
    });

    it("an owner may edit and resolve their own prop", async () => {
      renderApp("/props/14", { handlers: world() });
      expect(await screen.findByRole("button", { name: "Edit prop" })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Resolve" })).toBeInTheDocument();
    });

    it("someone else's prop has no back link, edit or resolve for an ordinary reader", async () => {
      renderApp("/props/24", { handlers: world({ forecasts: [] }) });
      await screen.findByRole("heading", { level: 1, name: "Olu will finish the draft" });
      expect(screen.queryByRole("link", { name: /^←/ })).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Edit prop" })).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Resolve" })).not.toBeInTheDocument();
    });

    it("a site admin may edit and resolve anyone's", async () => {
      renderApp("/props/24", { handlers: world({ user: users.admin, forecasts: [] }) });
      expect(await screen.findByRole("button", { name: "Edit prop" })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Resolve" })).toBeInTheDocument();
    });

    it("a prop of a competition links back to it, and its competition admin may edit", async () => {
      renderApp("/props/11", { handlers: world({ role: "admin", forecasts: [] }) });
      await screen.findByRole("heading", { level: 1, name: inCompetition.prop_text });
      expect(screen.getByRole("link", { name: "← 2026 Public Season" })).toHaveAttribute("href", "/competitions/1");
      expect(screen.getByRole("button", { name: "Edit prop" })).toBeInTheDocument();
    });

    it("a competition prop does not ask for a role unless it has a competition", async () => {
      // A personal prop has no competition: asking for a role would be
      // /competitions/null/role, which no handler answers (and the test fails).
      renderApp("/props/14", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "I will finish the draft this month" });
    });
  });

  describe("what the page refuses", () => {
    it("an id that is not a number is an Error sheet", async () => {
      renderApp("/props/abc", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Invalid prop ID 'abc'" });
      expect(sheet().code).toBe("Error");
    });

    it("a prop that does not exist is an Error sheet titled 'Prop not found'", async () => {
      renderApp("/props/999", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Prop not found" });
      expect(sheet().code).toBe("Error");
    });

    it("a 403 on the prop is a Locked sheet", async () => {
      renderApp("/props/14", {
        handlers: [failEndpoint("get", "/props/14", 403, "UNAUTHORIZED", "Nope"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "Nope" });
      expect(sheet().code).toBe("Locked");
    });

    it("another failure on the prop is an Error sheet titled with the message", async () => {
      renderApp("/props/14", {
        handlers: [failEndpoint("get", "/props/14", 500, "DATABASE_ERROR", "Failed to fetch prop"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "Failed to fetch prop" });
      expect(sheet().code).toBe("Error");
    });

    it("a failure on the forecasts is an Error sheet titled with the message", async () => {
      renderApp("/props/14", {
        handlers: [failEndpoint("get", "/forecasts", 500, "DATABASE_ERROR", "Failed to fetch forecasts"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "Failed to fetch forecasts" });
    });

    it("a failed role read just means not a competition admin", async () => {
      renderApp("/props/11", {
        handlers: [failEndpoint("get", "/competitions/1/role", 500, "DATABASE_ERROR", "Boom"), ...world({ forecasts: [] })],
      });
      await screen.findByRole("heading", { level: 1, name: inCompetition.prop_text });
      expect(screen.queryByRole("button", { name: "Edit prop" })).not.toBeInTheDocument();
    });
  });

  describe("forecasting, editing and resolving", () => {
    it("creates a forecast on a personal prop: POST /forecasts, 'Forecast recorded'", async () => {
      const create = recorder("post", "/forecasts", { id: 300 });
      renderApp("/props/14", { handlers: [create.handler, ...world({ forecasts: [] })] });
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: /^(—|\d+%)$/ }));
      const box = screen.getByLabelText("Your forecast, percent");
      await user.clear(box);
      await user.type(box, "65{Enter}");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast recorded")).toBeInTheDocument();
      expect(create.calls).toMatchObject([{ method: "POST", path: "/forecasts", body: { prop_id: 14, forecast: 0.65 } }]);
    });

    it("saves a pick-any forecast on a personal prop", async () => {
      const save = recorder("put", "/props/43/choice-forecast", { id: 301 });
      renderApp("/props/43", { handlers: [save.handler, ...world({ forecasts: [] })] });
      const user = userEvent.setup();
      for (const [name, v] of [["Red", "90"], ["Green", "80"], ["Blue", "15"]]) {
        const input = await screen.findByLabelText(`Your forecast for ${name}, percent`);
        await user.click(input);
        await user.clear(input);
        await user.type(input, `${v}{Enter}`);
      }
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast saved!")).toBeInTheDocument();
      expect(save.calls).toMatchObject([{ method: "PUT", path: "/props/43/choice-forecast" }]);
    });

    it("the owner edits their prop: PATCH, 'Prop updated!'", async () => {
      const patch = recorder("patch", "/props/14");
      renderApp("/props/14", { handlers: [patch.handler, ...world()] });
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: "Edit prop" }));
      const dialog = within(await screen.findByRole("dialog"));
      const claim = dialog.getByLabelText("The claim");
      await user.clear(claim);
      await user.type(claim, "I will finish the draft this week");
      await user.click(dialog.getByRole("button", { name: /^Update/ }));
      expect(await screen.findByText("Prop updated!")).toBeInTheDocument();
      expect(patch.calls).toMatchObject([{ method: "PATCH", path: "/props/14", body: { text: "I will finish the draft this week" } }]);
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    });

    it("shows a validation error from the API inside the edit dialog", async () => {
      const patch = recorder("patch", "/props/14", () =>
        apiError(400, "VALIDATION_ERROR", "Proposition text must be at least 8 characters long"),
      );
      renderApp("/props/14", { handlers: [patch.handler, ...world()] });
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: "Edit prop" }));
      const dialog = within(await screen.findByRole("dialog"));
      await user.type(dialog.getByLabelText("The claim"), " today");
      await user.click(dialog.getByRole("button", { name: /^Update/ }));
      expect((await dialog.findAllByText("Proposition text must be at least 8 characters long")).length).toBeGreaterThan(0);
    });

    it("the owner resolves their prop: PUT /props/{id}/resolution, 'Resolution updated!'", async () => {
      const put = recorder("put", "/props/14/resolution");
      renderApp("/props/14", { handlers: [put.handler, ...world()] });
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: "Resolve" }));
      const dialog = within(await screen.findByRole("dialog"));
      await user.click(dialog.getByRole("radio", { name: "True" }));
      await user.click(dialog.getByRole("button", { name: /^Resolve/ }));
      expect(await screen.findByText("Resolution updated!")).toBeInTheDocument();
      expect(put.calls).toMatchObject([{ method: "PUT", path: "/props/14/resolution", body: { resolution: true, overwrite: true } }]);
    });
  });
});
