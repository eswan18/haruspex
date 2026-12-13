import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { http, HttpResponse } from "msw";

import { apiError, apiPath } from "@/mocks/handlers";
import { competitionMembersHandlers } from "@/mocks/competition-members";
import { forecastsHandlers } from "@/mocks/forecasts";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";
import type { PropWithUserForecast } from "@/api/types.gen";

import {
  allProps,
  anyOfProp,
  doneBinary,
  oneOfProp,
  recorder,
  todoBinary,
} from "../test-support";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
});

const world = (user = users.member) => [
  ...sessionHandlers({ user }),
  ...forecastsHandlers({ withForecasts: allProps, user }),
];

/** The row (entryrow) holding a prop's claim. */
const row = (claim: string) =>
  within(
    screen.getByRole("link", { name: claim }).closest(".entryrow") as HTMLElement,
  );

async function setPercent(
  user: ReturnType<typeof userEvent.setup>,
  input: HTMLElement,
  value: string,
) {
  await user.click(input);
  await user.clear(input);
  await user.type(input, `${value}{Enter}`);
}

describe("/competitions/[competitionId]/props/open", () => {
  it("lists the props still open to forecast, from the default mock API", async () => {
    renderApp("/competitions/1/props/open?tab=all", { handlers: world() });
    expect(await screen.findByRole("heading", { level: 1, name: "2026 Public Season" })).toBeInTheDocument();
    for (const claim of [todoBinary, doneBinary, oneOfProp, anyOfProp]) {
      expect(screen.getByRole("link", { name: claim.prop_text })).toHaveAttribute(
        "href",
        `/props/${claim.prop_id}`,
      );
    }
    // Resolved, voided and past-deadline props are not open.
    expect(screen.queryByText("The bridge reopens before June")).not.toBeInTheDocument();
    expect(screen.queryByText("The vote passes by a wide margin")).not.toBeInTheDocument();
    expect(screen.queryByText("The event takes place as announced")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Overview" })).toHaveAttribute("href", "/competitions/1");
  });

  it("says the averages are held back, and marks none", async () => {
    renderApp("/competitions/1/props/open?tab=all", { handlers: world() });
    expect(
      await screen.findByText("The field average shows on each prop once forecasting closes."),
    ).toBeInTheDocument();
    expect(document.querySelectorAll(".gauge .crowd")).toHaveLength(0);
  });

  it("marks them for a site admin", async () => {
    renderApp("/competitions/1/props/open?tab=all", { handlers: world(users.admin) });
    await screen.findByRole("link", { name: doneBinary.prop_text });
    expect(document.querySelectorAll(".gauge .crowd")).toHaveLength(1);
    expect(screen.queryByText(/The field average shows/)).not.toBeInTheDocument();
  });

  it("starts on To do and keeps the filter in ?tab=", async () => {
    const { router } = renderApp("/competitions/1/props/open", { handlers: world() });
    await screen.findByRole("link", { name: todoBinary.prop_text });
    expect(screen.queryByRole("link", { name: doneBinary.prop_text })).not.toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: /^Done/ }));
    expect(await screen.findByRole("link", { name: doneBinary.prop_text })).toBeInTheDocument();
    expect(router.state.location.search).toBe("?tab=done");
    await user.click(screen.getByRole("button", { name: /^To do/ }));
    await waitFor(() => expect(router.state.location.search).toBe(""));
  });

  it("an unknown ?tab= falls back to To do", async () => {
    renderApp("/competitions/1/props/open?tab=scoring", { handlers: world() });
    await screen.findByRole("link", { name: todoBinary.prop_text });
    expect(screen.queryByRole("link", { name: doneBinary.prop_text })).not.toBeInTheDocument();
  });

  it("says so when nothing is open", async () => {
    renderApp("/competitions/1/props/open", {
      handlers: [...sessionHandlers({ user: users.member }), ...forecastsHandlers({ withForecasts: [] })],
    });
    expect(
      await screen.findByText("There is nothing open to forecast in this competition."),
    ).toBeInTheDocument();
  });

  describe("who sees Write a prop and Edit prop", () => {
    it("a site admin gets both", async () => {
      renderApp("/competitions/1/props/open?tab=all", { handlers: world(users.admin) });
      expect(await screen.findByRole("link", { name: "Write a prop →" })).toHaveAttribute(
        "href",
        "/competitions/1/props/new",
      );
      expect(screen.getAllByRole("button", { name: "Edit prop" }).length).toBeGreaterThan(0);
    });

    it("an ordinary reader gets neither", async () => {
      renderApp("/competitions/1/props/open?tab=all", { handlers: world() });
      await screen.findByRole("link", { name: todoBinary.prop_text });
      expect(screen.queryByRole("link", { name: "Write a prop →" })).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Edit prop" })).not.toBeInTheDocument();
    });

    it("the admin of a private competition gets both", async () => {
      renderApp("/competitions/2/props/open?tab=all", {
        handlers: [...world(), ...competitionMembersHandlers({ role: "admin" })],
      });
      expect(await screen.findByRole("link", { name: "Write a prop →" })).toHaveAttribute(
        "href",
        "/competitions/2/props/new",
      );
      expect(screen.getAllByRole("button", { name: "Edit prop" }).length).toBeGreaterThan(0);
    });
  });

  describe("forecasting from a row", () => {
    it("creates a binary forecast: POST /forecasts, 'Forecast recorded'", async () => {
      const create = recorder("post", "/forecasts", { id: 300 });
      renderApp("/competitions/1/props/open", { handlers: [create.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByRole("link", { name: todoBinary.prop_text });
      await setPercent(user, row(todoBinary.prop_text).getByLabelText("Your forecast, percent"), "65");
      await user.click(row(todoBinary.prop_text).getByRole("button", { name: "Save" }));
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

    it("updates a binary forecast: PATCH /forecasts/{id}, 'Forecast updated'", async () => {
      const update = recorder("patch", "/forecasts/21");
      renderApp("/competitions/1/props/open?tab=done", { handlers: [update.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByRole("link", { name: doneBinary.prop_text });
      await setPercent(user, row(doneBinary.prop_text).getByLabelText("Your forecast, percent"), "30");
      await user.click(row(doneBinary.prop_text).getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast updated")).toBeInTheDocument();
      expect(update.calls).toMatchObject([
        { method: "PATCH", path: "/forecasts/21", body: { forecast: 0.3 } },
      ]);
    });

    it("saves a pick-one forecast: PUT /props/{id}/choice-forecast, 'Forecast saved!'", async () => {
      const save = recorder("put", "/props/41/choice-forecast", { id: 301 });
      renderApp("/competitions/1/props/open", { handlers: [save.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByRole("link", { name: oneOfProp.prop_text });
      const r = row(oneOfProp.prop_text);
      await setPercent(user, r.getByLabelText("Your forecast for Red, percent"), "50");
      await setPercent(user, r.getByLabelText("Your forecast for Green, percent"), "30");
      // Not 100% yet, so no save.
      expect(r.getByRole("button", { name: "Save" })).toBeDisabled();
      await setPercent(user, r.getByLabelText("Your forecast for Blue, percent"), "20");
      await user.click(r.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast saved!")).toBeInTheDocument();
      expect(save.calls).toMatchObject([
        {
          method: "PUT",
          path: "/props/41/choice-forecast",
          body: {
            probabilities: [
              { option_id: 101, probability: 0.5 },
              { option_id: 102, probability: 0.3 },
              { option_id: 103, probability: 0.2 },
            ],
          },
        },
      ]);
    });

    it("saves a pick-any forecast, each option on its own", async () => {
      const save = recorder("put", "/props/42/choice-forecast", { id: 302 });
      renderApp("/competitions/1/props/open", { handlers: [save.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByRole("link", { name: anyOfProp.prop_text });
      const r = row(anyOfProp.prop_text);
      await setPercent(user, r.getByLabelText("Your forecast for Red, percent"), "90");
      await setPercent(user, r.getByLabelText("Your forecast for Green, percent"), "80");
      await setPercent(user, r.getByLabelText("Your forecast for Blue, percent"), "10");
      await user.click(r.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast saved!")).toBeInTheDocument();
      expect(save.calls).toMatchObject([
        {
          body: {
            probabilities: [
              { option_id: 101, probability: 0.9 },
              { option_id: 102, probability: 0.8 },
              { option_id: 103, probability: 0.1 },
            ],
          },
        },
      ]);
    });

    it("refetches the list after a save, so the row stops showing it as changed", async () => {
      let current = allProps;
      const update = recorder("patch", "/forecasts/21");
      renderApp("/competitions/1/props/open?tab=done", {
        handlers: [
          update.handler,
          http.get(apiPath("/props/with-forecasts"), () => HttpResponse.json(current)),
          ...world(),
        ],
      });
      const user = userEvent.setup();
      await screen.findByRole("link", { name: doneBinary.prop_text });
      current = allProps.map((p) =>
        p.prop_id === doneBinary.prop_id ? { ...p, user_forecast: 0.3 } : p,
      );
      await setPercent(user, row(doneBinary.prop_text).getByLabelText("Your forecast, percent"), "30");
      await user.click(row(doneBinary.prop_text).getByRole("button", { name: "Save" }));
      await screen.findByText("Forecast updated");
      // The refetched prop already holds 30%, so there is nothing left to save.
      await waitFor(() =>
        expect(row(doneBinary.prop_text).queryByRole("button", { name: "Save" })).toBeNull(),
      );
    });

    describe("a half-entered choice forecast survives saving another row", () => {
      /**
       * Types half a pick-one entry for oneOfProp, then saves the binary row,
       * whose save refetches the list. `refetched` is what the list holds by
       * then; the half entry must still be there either way.
       */
      async function enterThenSaveOther(refetched: PropWithUserForecast[]) {
        let current = allProps;
        const create = recorder("post", "/forecasts", { id: 300 });
        let reads = 0;
        renderApp("/competitions/1/props/open?tab=all", {
          handlers: [
            create.handler,
            http.get(apiPath("/props/with-forecasts"), () => {
              ++reads;
              return HttpResponse.json(current);
            }),
            ...world(),
          ],
        });
        const user = userEvent.setup();
        await screen.findByRole("link", { name: oneOfProp.prop_text });
        await setPercent(user, row(oneOfProp.prop_text).getByLabelText("Your forecast for Red, percent"), "50");
        expect(row(oneOfProp.prop_text).getByText("50%")).toBeInTheDocument();
        current = refetched;
        const before = reads;
        await setPercent(user, row(todoBinary.prop_text).getByLabelText("Your forecast, percent"), "65");
        await user.click(row(todoBinary.prop_text).getByRole("button", { name: "Save" }));
        await screen.findByText("Forecast recorded");
        await waitFor(() => expect(reads).toBeGreaterThan(before));
        // Let the refetched list render.
        await waitFor(() =>
          expect(row(todoBinary.prop_text).queryByText(/To do/)).toBeNull(),
        );
        return row(oneOfProp.prop_text);
      }

      it("when another reader's forecast moved its community average", async () => {
        const r = await enterThenSaveOther(
          allProps.map((p) =>
            p.prop_id === todoBinary.prop_id
              ? { ...p, user_forecast: 0.65, user_forecast_id: 300 }
              : p.prop_id === oneOfProp.prop_id
                ? {
                    ...p,
                    options: p.options.map((o) => ({ ...o, community_average: 0.4 })),
                  }
                : p,
          ),
        );
        expect(r.getByLabelText("Your forecast for Red, percent")).toHaveValue("50");
        expect(r.getByText("50%")).toBeInTheDocument();
      });

      it("when nothing about it changed", async () => {
        const r = await enterThenSaveOther(
          allProps.map((p) =>
            p.prop_id === todoBinary.prop_id
              ? { ...p, user_forecast: 0.65, user_forecast_id: 300 }
              : p,
          ),
        );
        expect(r.getByLabelText("Your forecast for Red, percent")).toHaveValue("50");
      });
    });

    it("shows the API's message in a toast when a forecast is refused", async () => {
      const create = recorder("post", "/forecasts", () =>
        apiError(400, "VALIDATION_ERROR", "Forecast must be between 0 and 1"),
      );
      renderApp("/competitions/1/props/open", { handlers: [create.handler, ...world()] });
      const user = userEvent.setup();
      await screen.findByRole("link", { name: todoBinary.prop_text });
      await setPercent(user, row(todoBinary.prop_text).getByLabelText("Your forecast, percent"), "65");
      await user.click(row(todoBinary.prop_text).getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Forecast must be between 0 and 1")).toBeInTheDocument();
      expect(screen.queryByText("Forecast recorded")).not.toBeInTheDocument();
      // The entry is still there to be corrected.
      expect(row(todoBinary.prop_text).getByRole("button", { name: "Save" })).toBeEnabled();
    });
  });

  describe("editing a prop (admin)", () => {
    it("PATCHes the prop and says 'Prop updated!'", async () => {
      const patch = recorder("patch", "/props/11");
      renderApp("/competitions/1/props/open", { handlers: [patch.handler, ...world(users.admin)] });
      const user = userEvent.setup();
      await screen.findByRole("link", { name: todoBinary.prop_text });
      await user.click(row(todoBinary.prop_text).getByRole("button", { name: "Edit prop" }));
      const dialog = within(await screen.findByRole("dialog"));
      const claim = dialog.getByLabelText("The claim");
      await user.clear(claim);
      await user.type(claim, "It will pour in Chicago on Friday");
      await user.click(dialog.getByRole("button", { name: /^Update/ }));
      expect(await screen.findByText("Prop updated!")).toBeInTheDocument();
      expect(patch.calls).toMatchObject([
        {
          method: "PATCH",
          path: "/props/11",
          body: { text: "It will pour in Chicago on Friday", notes: null },
        },
      ]);
      await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    });

    it("renames a choice prop's options with PUT /props/{id}/options, then 'Option labels updated!'", async () => {
      const patch = recorder("patch", "/props/41");
      const options = recorder("put", "/props/41/options");
      renderApp("/competitions/1/props/open", {
        handlers: [patch.handler, options.handler, ...world(users.admin)],
      });
      const user = userEvent.setup();
      await screen.findByRole("link", { name: oneOfProp.prop_text });
      await user.click(row(oneOfProp.prop_text).getByRole("button", { name: "Edit prop" }));
      const dialog = within(await screen.findByRole("dialog"));
      const red = dialog.getByLabelText("Option 1");
      await user.clear(red);
      await user.type(red, "Crimson");
      await user.click(dialog.getByRole("button", { name: /^Update/ }));
      expect(await screen.findByText("Option labels updated!")).toBeInTheDocument();
      expect(options.calls).toMatchObject([
        {
          method: "PUT",
          path: "/props/41/options",
          body: {
            options: [
              { id: 101, text: "Crimson" },
              { id: 102, text: "Green" },
              { id: 103, text: "Blue" },
            ],
          },
        },
      ]);
    });

    it("shows the API's refusal inside the dialog", async () => {
      const patch = recorder("patch", "/props/11", () =>
        apiError(403, "UNAUTHORIZED", "Only admins can edit props"),
      );
      renderApp("/competitions/1/props/open", { handlers: [patch.handler, ...world(users.admin)] });
      const user = userEvent.setup();
      await screen.findByRole("link", { name: todoBinary.prop_text });
      await user.click(row(todoBinary.prop_text).getByRole("button", { name: "Edit prop" }));
      const dialog = within(await screen.findByRole("dialog"));
      const claim = dialog.getByLabelText("The claim");
      await user.type(claim, " today");
      await user.click(dialog.getByRole("button", { name: /^Update/ }));
      expect((await dialog.findAllByText("Only admins can edit props")).length).toBeGreaterThan(0);
      expect(screen.getByRole("dialog")).toBeInTheDocument();
    });
  });

  describe("when the API refuses", () => {
    it("a 403 on the props is a Locked sheet", async () => {
      renderApp("/competitions/1/props/open", {
        handlers: [
          failEndpoint("get", "/props/with-forecasts", 403, "UNAUTHORIZED", "Nope"),
          ...world(),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Nope" });
      expect(sheet().code).toBe("Locked");
    });

    it("a 404 on the props is an Error sheet titled with the message", async () => {
      renderApp("/competitions/1/props/open", {
        handlers: [
          failEndpoint("get", "/props/with-forecasts", 404, "NOT_FOUND", "No such props"),
          ...world(),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "No such props" });
      expect(sheet().code).toBe("Error");
    });

    it("a 404 for the competition is an Error sheet", async () => {
      renderApp("/competitions/99/props/open", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Competition not found" });
      expect(sheet().code).toBe("Error");
    });

    it("a private competition the reader is not in is the Locked sheet", async () => {
      renderApp("/competitions/2/props/open", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Private Competition" });
      expect(sheet().code).toBe("Locked");
    });
  });
});
