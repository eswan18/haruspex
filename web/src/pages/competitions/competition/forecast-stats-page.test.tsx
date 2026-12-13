import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { competitionMembersHandlers } from "@/mocks/competition-members";
import { forecastsHandlers } from "@/mocks/forecasts";
import { vForecast, vProp } from "@/mocks/builders";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { propsHandlers } from "@/mocks/props";
import { renderApp } from "@/test/render";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
});

/** Forecasting has closed, so everyone's forecasts are there to read. */
const past = { competition_forecasts_close_date: new Date("2021-01-01T00:00:00Z") };
const closedProp = vProp({ prop_id: 11, ...past });
const openProp = vProp({ prop_id: 15, prop_text: "The bridge will reopen on time" });
const mineOnOpen = vForecast({ forecast_id: 700, prop_id: 15, prop_text: openProp.prop_text });
const theirsOnOpen = vForecast({
  ...mineOnOpen,
  forecast_id: 701,
  user_id: users.other.id,
  user_name: users.other.name,
});

/** Five forecasters on prop 11 and one choice-prop forecast, which is ignored. */
const crowd = [
  ...[0.1, 0.3, 0.5, 0.7, 0.95].map((p, i) =>
    vForecast({
      forecast_id: 500 + i,
      prop_id: 11,
      prop_text: "It will rain in Chicago on Friday",
      forecast: p,
      user_id: i + 2,
      user_name: ["Mel Member", "Pat", "Quinn", "Rae", "Sam"][i],
      competition_id: 1,
      ...past,
    }),
  ),
  vForecast({
    forecast_id: 600,
    prop_id: 41,
    prop_text: "Which colour wins the logo vote",
    prop_kind: "one_of",
    forecast: null,
    competition_id: 1,
  }),
];

const world = (list = crowd, user = users.member, props = [closedProp]) => [
  ...sessionHandlers({ user }),
  ...forecastsHandlers({ list, user }),
  ...propsHandlers({ list: props }),
];

describe("/competitions/[competitionId]/forecast-stats", () => {
  it("renders from the default mock API", async () => {
    renderApp("/competitions/1/forecast-stats", {
      handlers: sessionHandlers({ user: users.member }),
    });
    expect(await screen.findByRole("heading", { level: 1, name: "2026 Public Season" })).toBeInTheDocument();
    expect(screen.getByText(/Forecast stats/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Overview" })).toHaveAttribute("href", "/competitions/1");
  });

  it("counts the binary forecasts and forecasters, ignoring choice props", async () => {
    renderApp("/competitions/1/forecast-stats", { handlers: world() });
    await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
    expect(screen.getByText(/5 forecasts from 5/)).toBeInTheDocument();
    expect(screen.queryByText("Which colour wins the logo vote")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "It will rain in Chicago on Friday" })).toHaveAttribute("href", "/props/11");
  });

  it("starts on Most divisive, and an unknown ?view= falls back to it", async () => {
    renderApp("/competitions/1/forecast-stats?view=nonsense", { handlers: world() });
    await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
    expect(screen.getByRole("tab", { name: "Most divisive" })).toHaveAttribute("aria-selected", "true");
  });

  it("keeps the tab in ?view=, replacing the history entry", async () => {
    const { router } = renderApp("/competitions/1/forecast-stats", { handlers: world() });
    await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "Boldest takes" }));
    expect(router.state.location.search).toBe("?view=boldest");
    expect(screen.getByRole("tab", { name: "Boldest takes" })).toHaveAttribute("aria-selected", "true");
    await user.click(screen.getByRole("tab", { name: "Certainty" }));
    expect(router.state.location.search).toBe("?view=certainty");
  });

  it("says so when nobody has forecast a binary prop", async () => {
    renderApp("/competitions/1/forecast-stats", { handlers: world([]) });
    expect(
      await screen.findByText("Nobody has forecasted a binary prop in this competition yet."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("tab")).not.toBeInTheDocument();
  });

  describe("while a prop is open", () => {
    it("shows nothing but that the forecasts come later, not the reader's own as a crowd", async () => {
      renderApp("/competitions/1/forecast-stats", {
        handlers: world([mineOnOpen, theirsOnOpen], users.member, [openProp]),
      });
      expect(
        await screen.findByText(
          "Nothing to read yet. The forecasts on a prop show once its forecasting closes.",
        ),
      ).toBeInTheDocument();
      expect(screen.queryByText(/forecasts from/)).not.toBeInTheDocument();
      expect(screen.queryByRole("tab")).not.toBeInTheDocument();
      expect(screen.queryByText(openProp.prop_text)).not.toBeInTheDocument();
    });

    it("builds the stats from the closed props and says how many are left out", async () => {
      renderApp("/competitions/1/forecast-stats", {
        handlers: world([...crowd, mineOnOpen, theirsOnOpen], users.member, [closedProp, openProp]),
      });
      expect(
        await screen.findByText("One binary prop is still open and is left out until its forecasting closes."),
      ).toBeInTheDocument();
      expect(screen.getByText(/5 forecasts from 5/)).toBeInTheDocument();
      expect(screen.queryByText(openProp.prop_text)).not.toBeInTheDocument();
    });

    it("shows a site admin everything", async () => {
      renderApp("/competitions/1/forecast-stats", {
        handlers: world([...crowd, mineOnOpen, theirsOnOpen], users.admin, [closedProp, openProp]),
      });
      expect(await screen.findByText(/7 forecasts from 5/)).toBeInTheDocument();
      expect(screen.getByRole("link", { name: openProp.prop_text })).toBeInTheDocument();
      expect(screen.queryByText(/left out/)).not.toBeInTheDocument();
    });
  });

  describe("when access is refused", () => {
    it("a 404 for the competition is an Error sheet", async () => {
      renderApp("/competitions/99/forecast-stats", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Competition not found" });
      expect(sheet().code).toBe("Error");
    });

    it("a private competition the reader is not in is the Locked sheet", async () => {
      renderApp("/competitions/2/forecast-stats", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Private Competition" });
      expect(sheet().code).toBe("Locked");
    });

    it("a private competition's member may read it", async () => {
      renderApp("/competitions/2/forecast-stats", {
        handlers: [...world(), ...competitionMembersHandlers({ role: "forecaster" })],
      });
      expect(await screen.findByRole("heading", { level: 1, name: "Office Pool" })).toBeInTheDocument();
    });

    it("an upcoming competition is closed to a reader", async () => {
      renderApp("/competitions/3/forecast-stats", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Competition Not Available" });
      expect(sheet().code).toBe("Locked");
    });

    it("but open to a site admin", async () => {
      renderApp("/competitions/3/forecast-stats", { handlers: world(crowd, users.admin) });
      expect(await screen.findByRole("heading", { level: 1, name: "2999 Future Season" })).toBeInTheDocument();
    });

    it("a 403 on the forecasts is a Locked sheet", async () => {
      renderApp("/competitions/1/forecast-stats", {
        handlers: [failEndpoint("get", "/forecasts", 403, "UNAUTHORIZED", "Nope"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "Nope" });
      expect(sheet().code).toBe("Locked");
    });

    it("another failure on the forecasts is an Error sheet titled with the message", async () => {
      renderApp("/competitions/1/forecast-stats", {
        handlers: [failEndpoint("get", "/forecasts", 500, "DATABASE_ERROR", "Failed to fetch forecasts"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "Failed to fetch forecasts" });
      expect(sheet().code).toBe("Error");
    });
  });
});
