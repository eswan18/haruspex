import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { competitionMembersHandlers } from "@/mocks/competition-members";
import { forecastsHandlers } from "@/mocks/forecasts";
import { vForecast } from "@/mocks/builders";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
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

const world = (list = crowd, user = users.member) => [
  ...sessionHandlers({ user }),
  ...forecastsHandlers({ list }),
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
