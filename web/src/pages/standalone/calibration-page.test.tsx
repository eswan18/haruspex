import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { vForecast } from "@/mocks/builders";
import { forecastsHandlers } from "@/mocks/forecasts";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

const resolved = (id: number, forecast: number, yes: boolean, over = {}) =>
  vForecast({
    forecast_id: id,
    forecast,
    resolution_id: id,
    resolution: yes,
    resolution_voided: false,
    score: 0.1,
    ...over,
  });

const world = (list = [resolved(1, 0.7, true), resolved(2, 0.7, false), resolved(3, 0.2, false)]) => [
  ...sessionHandlers({ user: users.member }),
  ...forecastsHandlers({ list }),
];

describe("/standalone/calibration", () => {
  it("renders from the default mock API: one resolved forecast", async () => {
    renderApp("/standalone/calibration", { handlers: sessionHandlers({ user: users.member }) });
    expect(await screen.findByRole("heading", { level: 1, name: "Calibration" })).toBeInTheDocument();
    expect(screen.getByText(/1 resolved forecast\b/)).toBeInTheDocument();
    expect(screen.getByText(/Brier 0\.010/)).toBeInTheDocument();
  });

  it("shows the loading sheet while the forecasts are read", async () => {
    renderApp("/standalone/calibration", { handlers: world() });
    expect(await screen.findByLabelText("Loading your calibration")).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "Calibration" });
  });

  it("buckets the reader's resolved binary forecasts into bands", async () => {
    renderApp("/standalone/calibration", { handlers: world() });
    await screen.findByRole("heading", { level: 1, name: "Calibration" });
    expect(screen.getByText(/3 resolved forecasts/)).toBeInTheDocument();
    const bands = document.querySelectorAll(".band");
    expect(bands).toHaveLength(2);
    const seventy = Array.from(bands).find((b) => b.textContent?.includes("70%"))!;
    expect(within(seventy as HTMLElement).getByText("2")).toBeInTheDocument();
    expect(within(seventy as HTMLElement).getByText("50%")).toBeInTheDocument();
  });

  it("leaves out unresolved forecasts and choice props", async () => {
    renderApp("/standalone/calibration", {
      handlers: world([
        resolved(1, 0.7, true),
        vForecast({ forecast_id: 2, forecast: 0.5 }),
        resolved(3, null as unknown as number, true, { prop_kind: "one_of", forecast: null }),
      ]),
    });
    await screen.findByRole("heading", { level: 1, name: "Calibration" });
    expect(screen.getByText(/· 1 resolved forecast\b/)).toBeInTheDocument();
  });

  it("asks only for the reader's own forecasts", async () => {
    let query = "";
    const { http, HttpResponse } = await import("msw");
    const { apiPath } = await import("@/mocks/handlers");
    renderApp("/standalone/calibration", {
      handlers: [
        http.get(apiPath("/forecasts"), ({ request }) => {
          query = new URL(request.url).search;
          return HttpResponse.json([]);
        }),
        ...world(),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Calibration" });
    expect(new URLSearchParams(query).get("user_id")).toBe("2");
  });

  it("says so when nothing has resolved", async () => {
    renderApp("/standalone/calibration", { handlers: world([]) });
    expect(
      await screen.findByText(/Nothing you have forecasted has resolved yet, so there is no calibration to read/),
    ).toBeInTheDocument();
  });

  it("a failed read prints as an empty record, not an error sheet (as before)", async () => {
    renderApp("/standalone/calibration", {
      handlers: [failEndpoint("get", "/forecasts", 500, "DATABASE_ERROR", "Failed to fetch forecasts"), ...world()],
    });
    expect(await screen.findByText(/Nothing you have forecasted has resolved yet/)).toBeInTheDocument();
    expect(document.querySelector(".hxstop")).toBeNull();
  });

  it("offers the competition filter only when there is more than one, and filters by it", async () => {
    renderApp("/standalone/calibration", {
      handlers: world([
        resolved(1, 0.7, true, { competition_id: 1, competition_name: "2026 Public Season" }),
        resolved(2, 0.3, false, { competition_id: 2, competition_name: "Office Pool" }),
      ]),
    });
    await screen.findByRole("heading", { level: 1, name: "Calibration" });
    expect(screen.getByText(/2 resolved forecasts/)).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("combobox", { name: "Competition" }));
    await user.click(await screen.findByRole("option", { name: "Office Pool" }));
    expect(await screen.findByText(/· 1 resolved forecast\b/)).toBeInTheDocument();
  });

  it("has no competition filter with one competition", async () => {
    renderApp("/standalone/calibration", { handlers: world() });
    await screen.findByRole("heading", { level: 1, name: "Calibration" });
    expect(screen.queryByRole("combobox", { name: "Competition" })).not.toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Period" })).toBeInTheDocument();
  });

  it("the period filter drops forecasts made before the cutoff", async () => {
    renderApp("/standalone/calibration", {
      handlers: world([
        resolved(1, 0.7, true, { forecast_created_at: new Date() }),
        resolved(2, 0.3, false, { forecast_created_at: new Date("2020-01-01T00:00:00Z") }),
      ]),
    });
    await screen.findByRole("heading", { level: 1, name: "Calibration" });
    expect(screen.getByText(/2 resolved forecasts/)).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("combobox", { name: "Period" }));
    const options = await screen.findAllByRole("option");
    await user.click(options[1]);
    expect(await screen.findByText(/· 1 resolved forecast\b/)).toBeInTheDocument();
  });
});
