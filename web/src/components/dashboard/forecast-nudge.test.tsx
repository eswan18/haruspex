import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { PropWithUserForecast } from "@/api/types.gen";
import { competitions, users } from "@/mocks/fixtures";
import { apiError, apiPath, sessionHandlers } from "@/mocks/handlers";
import {
  doneBinary,
  oneOfProp,
  todoBinary,
} from "@/pages/competitions/competition/test-support";
import { renderApp } from "@/test/render";

import { takingForecasts } from "./forecast-nudge";

/** E25 answered per competition, as the real server filters it. */
const propsByCompetition = (rows: Record<number, PropWithUserForecast[]>) =>
  http.get(apiPath("/props/with-forecasts"), ({ request }) => {
    const id = Number(new URL(request.url).searchParams.get("competition_id"));
    return HttpResponse.json(rows[id] ?? []);
  });

/** The public season, owed two of three open props. */
const world = () => [
  propsByCompetition({
    [competitions.open.id]: [todoBinary, doneBinary, oneOfProp],
  }),
  ...sessionHandlers({ user: users.member, competitions: [competitions.open] }),
];

describe("the dashboard's forecasts-open notice", () => {
  it("says how many props are owed and links to the run", async () => {
    renderApp("/", { handlers: world() });
    const dialog = await screen.findByRole("dialog", { name: "Forecasts open" });
    expect(
      within(dialog).getByText("The 2026 Public Season is taking forecasts."),
    ).toBeInTheDocument();
    expect(dialog.querySelector(".riso-nudge-fig .ink")?.textContent).toBe("2");
    expect(
      within(dialog).getByText("props still need your forecast"),
    ).toBeInTheDocument();
    expect(within(dialog).getByText(/^Closes .+ days left$/)).toBeInTheDocument();
    expect(
      within(dialog).getByRole("link", { name: "Start forecasting" }),
    ).toHaveAttribute("href", "/competitions/1/forecast");
  });

  it("goes away on Not now for good, and leaves a band in its place", async () => {
    const user = userEvent.setup();
    const first = renderApp("/", { handlers: world() });
    const dialog = await screen.findByRole("dialog", { name: "Forecasts open" });
    // While the dialog is up it is the notice; the band is not there as well.
    expect(document.querySelector(".riso-forecast-band")).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "Not now" }));
    await waitFor(() =>
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
    );

    // The band says the same thing and leads to the run.
    const band = within(
      screen.getByRole("complementary", { name: "Forecasts open" }),
    );
    expect(band.getByText("2026 Public Season")).toBeInTheDocument();
    expect(band.getByText(/props need your forecast/)).toBeInTheDocument();
    expect(band.getByRole("link", { name: "Start forecasting" })).toHaveAttribute(
      "href",
      "/competitions/1/forecast",
    );
    // So does the season's own line.
    expect(screen.getByText("2 to forecast")).toBeInTheDocument();

    // A later load does not raise the dialog again: the band is there instead.
    first.unmount();
    renderApp("/", { handlers: world() });
    expect(
      await screen.findByRole("complementary", { name: "Forecasts open" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("speaks for the season that closes soonest", async () => {
    const sooner = {
      ...competitions.open,
      id: 8,
      name: "2027 Spring Cup",
      forecasts_close_date: new Date("2998-01-01T00:00:00Z"),
    };
    renderApp("/", {
      handlers: [
        propsByCompetition({
          [competitions.open.id]: [todoBinary],
          [sooner.id]: [
            { ...todoBinary, competition_id: sooner.id },
          ],
        }),
        ...sessionHandlers({
          user: users.member,
          competitions: [competitions.open, sooner],
        }),
      ],
    });
    const dialog = await screen.findByRole("dialog", { name: "Forecasts open" });
    expect(
      within(dialog).getByText("The 2027 Spring Cup is taking forecasts."),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText("prop still needs your forecast"),
    ).toBeInTheDocument();
  });

  it("leaves out a season whose read failed, and keeps the rest", async () => {
    const officeProp = {
      ...todoBinary,
      prop_id: 51,
      competition_id: competitions.private.id,
      competition_is_private: true,
      competition_forecasts_close_date: null,
    };
    renderApp("/", {
      handlers: [
        http.get(apiPath("/props/with-forecasts"), ({ request }) =>
          new URL(request.url).searchParams.get("competition_id") === "1"
            ? apiError(500, "DATABASE_ERROR", "Failed to fetch props")
            : HttpResponse.json([officeProp]),
        ),
        ...sessionHandlers({
          user: users.member,
          competitions: [competitions.private, competitions.open],
        }),
      ],
    });
    const dialog = await screen.findByRole("dialog", { name: "Forecasts open" });
    // A private competition has no season close date, so no closing line.
    expect(
      within(dialog).getByText("The Office Pool is taking forecasts."),
    ).toBeInTheDocument();
    expect(within(dialog).queryByText(/^Closes/)).not.toBeInTheDocument();
    // Only the Office Pool has a line; the failed season just has none.
    expect(screen.getAllByText(/ to forecast$/)).toHaveLength(1);
    expect(document.querySelector(".hxstop")).toBeNull();
  });

  it("does not open when nothing is owed", async () => {
    let asked = 0;
    renderApp("/", {
      handlers: [
        http.get(apiPath("/props/with-forecasts"), () => {
          asked += 1;
          return HttpResponse.json([doneBinary]);
        }),
        ...sessionHandlers({ user: users.member, competitions: [competitions.open] }),
      ],
    });
    await screen.findByRole("link", { name: /2026 Public Season/ });
    await waitFor(() => expect(asked).toBe(1));
    // The read has been answered; the page settles with no notice and no line.
    await waitFor(() =>
      expect(screen.getByRole("link", { name: /2026 Public Season/ })).toBeInTheDocument(),
    );
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.queryByText(/ to forecast$/)).not.toBeInTheDocument();
  });
});

describe("takingForecasts", () => {
  it("gives a season or a pool its article, and leaves anything else bare", () => {
    expect(takingForecasts("2027 Season")).toBe("The 2027 Season is taking forecasts.");
    expect(takingForecasts("The Big Pool")).toBe("The Big Pool is taking forecasts.");
    expect(takingForecasts("Ethan's Pool")).toBe("Ethan's Pool is taking forecasts.");
    expect(takingForecasts("Haruspex 2027")).toBe("Haruspex 2027 is taking forecasts.");
  });
});
