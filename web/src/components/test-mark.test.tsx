import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { keys } from "@/api/keys";
import type { VUser } from "@/api/types.gen";
import {
  competitionScore,
  userScoreBreakdown,
  vCompetitionMember,
  vFeatureFlag,
  vForecast,
  vProp,
} from "@/mocks/builders";
import { competitionMembersHandlers } from "@/mocks/competition-members";
import { featureFlagsHandlers } from "@/mocks/feature-flags";
import { users } from "@/mocks/fixtures";
import { forecastsHandlers } from "@/mocks/forecasts";
import { apiPath, failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { propsHandlers } from "@/mocks/props";
import { scoresHandlers } from "@/mocks/scores";
import { renderApp, renderWithProviders } from "@/test/render";

import { TestMark } from "./test-mark";

const directory = [users.admin, users.member, users.other].map((u) => ({ ...u, is_test: true }));
const marks = () => document.querySelectorAll(".riso-test");

/** E31 with every account marked, counting how often it is asked for. */
function marked() {
  const seen = { count: 0 };
  const handler = http.get(apiPath("/users"), () => {
    seen.count++;
    return HttpResponse.json(directory);
  });
  return { seen, handler };
}

const past = { competition_forecasts_close_date: new Date("2021-01-01T00:00:00Z") };
const crowd = [users.member, users.other, ...["Pat", "Quinn", "Rae"].map((name, i) => ({ id: 70 + i, name }))].map(
  (u, i) =>
    vForecast({
      forecast_id: 500 + i,
      prop_id: 11,
      user_id: u.id,
      user_name: u.name,
      forecast: 0.1 + i * 0.2,
      competition_id: 1,
      ...past,
    }),
);
const closed = vProp({ prop_id: 11, competition_id: 1, ...past });

/** The app as `user`, with five people's forecasts on one closed prop. */
function open(url: string, user: VUser) {
  const { handler, seen } = marked();
  renderApp(url, {
    handlers: [
      handler,
      ...sessionHandlers({ user }),
      ...forecastsHandlers({ list: crowd, user }),
      ...propsHandlers({ list: [closed], byId: () => ({ ...closed, options: [] }), user }),
      ...scoresHandlers({
        scores: {
          ...competitionScore,
          incomplete_user_ids: [],
          overall_scores: [users.other, users.member, users.admin].map((u, i) => ({
            user_id: u.id,
            user_name: u.name,
            score: 0.1 * (i + 1),
          })),
        },
        breakdown: userScoreBreakdown({ user_id: users.other.id, user_name: users.other.name }),
      }),
      ...competitionMembersHandlers({
        role: "forecaster",
        members: [users.member, users.other].map((u) =>
          vCompetitionMember({ user_id: u.id, user_name: u.name }),
        ),
      }),
    ],
  });
  return seen;
}

// Pages an ordinary member can open too, with a name other than theirs on them.
const shared = [
  ["the dashboard's leaders", "/"],
  ["the standings", "/competitions/1/standings"],
  ["one forecaster's scores", "/competitions/1/scores/user/3"],
  ["the members of a competition", "/competitions/2/members"],
  ["the forecasts on a prop", "/competitions/1/props/11"],
  ["the boldest takes", "/competitions/1/forecast-stats?view=boldest"],
  ["the certainty table", "/competitions/1/forecast-stats?view=certainty"],
];

describe("TestMark", () => {
  it.each(shared)("marks a test account to a site admin on %s", async (_, url) => {
    open(url, users.admin);
    await waitFor(() => expect(marks().length).toBeGreaterThan(0));
    expect(marks()[0]).toHaveTextContent("Test");
  });

  it.each(shared)("says nothing to anyone else on %s, and never asks for the directory", async (_, url) => {
    const seen = open(url, users.member);
    await screen.findAllByText(/Olu Other/);
    expect(marks()).toHaveLength(0);
    expect(seen.count).toBe(0);
  });

  it("marks a feature flag override, and names one in the picker", async () => {
    const user = userEvent.setup();
    const { handler } = marked();
    renderApp("/admin/feature-flags", {
      handlers: [
        handler,
        ...featureFlagsHandlers([
          vFeatureFlag({ id: 5, name: "beta", user_id: users.member.id, enabled: true, user_name: users.member.name }),
        ]),
        ...sessionHandlers({ user: users.admin }),
      ],
    });
    await user.click(await screen.findByRole("button", { name: "beta — 1 user-level flag" }));
    await waitFor(() => expect(marks()).toHaveLength(1));
    await user.click(screen.getByRole("button", { name: "+ Add forecaster" }));
    expect(await screen.findByRole("option", { name: "Olu Other (test)" })).toBeInTheDocument();
  });

  it("marks whoever sent a suggestion", async () => {
    const { handler } = marked();
    renderApp("/admin/suggested-props", { handlers: [handler, ...sessionHandlers({ user: users.admin })] });
    await waitFor(() => expect(marks().length).toBeGreaterThan(0));
  });

  it("marks one in the add-member list", async () => {
    const user = userEvent.setup();
    const { handler } = marked();
    renderApp("/competitions/2/members", {
      handlers: [
        handler,
        ...sessionHandlers({ user: users.admin }),
        ...competitionMembersHandlers({
          role: "admin",
          eligible: [
            { id: users.other.id, name: "Olu Other", username: "olu" },
            { id: 77, name: "Pat Person", username: null },
          ],
        }),
      ],
    });
    await user.click(await screen.findByRole("button", { name: "+ Add member" }));
    await user.click(await screen.findByRole("button", { name: "Who" }));
    const option = await screen.findByRole("option", { name: /Olu Other/ });
    expect(await within(option).findByText("Test")).toBeInTheDocument();
    expect(within(screen.getByRole("option", { name: /Pat Person/ })).queryByText("Test")).toBeNull();
    // The choice keeps it once made.
    await user.click(option);
    expect(within(screen.getByRole("button", { name: "Who" })).getByText("Test")).toBeInTheDocument();
  });

  it("does not mark an ordinary account", async () => {
    const { handler } = marked();
    const { queryClient } = renderWithProviders(
      <>
        <TestMark userId={77} />
        <TestMark userId={3} />
      </>,
      { handlers: [handler, ...sessionHandlers({ user: users.admin })] },
    );
    await screen.findByText("Test");
    expect(queryClient.getQueryData(keys.users.list({}))).toBeDefined();
    expect(marks()).toHaveLength(1);
  });

  it("is not read from a cached directory once the reader is not an admin", async () => {
    const { handler, seen } = marked();
    const { queryClient } = renderWithProviders(<TestMark userId={3} />, {
      handlers: [handler, ...sessionHandlers({ user: users.member, impersonating: true })],
    });
    queryClient.setQueryData(keys.users.list({}), directory);
    await waitFor(() => expect(queryClient.getQueryData(keys.me)).toBeDefined());
    expect(marks()).toHaveLength(0);
    expect(seen.count).toBe(0);
  });

  it("leaves the page alone when the directory cannot be read", async () => {
    renderApp("/competitions/1/standings", {
      handlers: [
        failEndpoint("get", "/users", 500, "DATABASE_ERROR", "Failed to fetch users"),
        ...sessionHandlers({ user: users.admin }),
      ],
    });
    expect(await screen.findByText(/Full standings/)).toBeInTheDocument();
    expect(screen.queryByText("Failed to fetch users")).not.toBeInTheDocument();
    expect(marks()).toHaveLength(0);
  });
});
