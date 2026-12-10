import { screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { benchmarksHandlers, sampleBenchmark } from "@/mocks/benchmarks";
import { users } from "@/mocks/fixtures";
import { apiPath, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { routes } from "./route-table";

describe("the route table", () => {
  it("registers every page once", () => {
    expect(routes.map((route) => route.page).sort((a, b) => a - b)).toEqual(
      Array.from({ length: 35 }, (_, index) => index + 1),
    );
    expect(new Set(routes.map((route) => route.path)).size).toBe(35);
  });

  it("guards each page as the old app did", () => {
    const access = Object.fromEntries(
      routes.map((route) => [route.path, route.access]),
    );
    expect(access).toEqual({
      "/": "public",
      "/login": "public",
      "/help": "public",
      "/unsubscribe": "public",
      "/account": "signed-in",
      "/competitions": "signed-in",
      "/competitions/:competitionId": "signed-in",
      "/competitions/:competitionId/benchmarks": "signed-in",
      "/competitions/:competitionId/benchmarks/new": "signed-in",
      "/competitions/:competitionId/benchmarks/:benchmarkId/edit": "signed-in",
      "/competitions/:competitionId/standings": "signed-in",
      "/competitions/:competitionId/forecast-stats": "signed-in",
      "/competitions/:competitionId/members": "signed-in",
      "/competitions/:competitionId/props/open": "signed-in",
      "/competitions/:competitionId/props/awaiting": "signed-in",
      "/competitions/:competitionId/props/resolved": "signed-in",
      "/competitions/:competitionId/props/new": "signed-in",
      "/competitions/:competitionId/props/:propId": "signed-in",
      "/competitions/:competitionId/scores/user/:userId": "signed-in",
      "/props": "signed-in",
      "/props/new": "signed-in",
      "/props/suggest": "signed-in",
      "/props/:propId": "signed-in",
      "/standalone/calibration": "signed-in",
      "/admin": "admin",
      "/admin/users": "admin",
      "/admin/users/:userId": "admin",
      "/admin/users/:userId/email": "admin",
      "/admin/competitions": "admin",
      "/admin/announcements": "admin",
      "/admin/feature-flags": "admin",
      "/admin/suggested-props": "admin",
      "/admin/stats": "admin",
      "/admin/forecast-progress": "admin",
      "/competitions/:competitionId/forecast": "signed-in",
    });
  });

  it("gives literal segments precedence over the id beside them", async () => {
    // `/props/new` and `/props/suggest` sit beside `/props/:propId`, and
    // `/competitions/:id/props/new|open|...` beside `.../props/:propId`.
    // `/props/new` is the personal-prop form, behind the flag; with the flag
    // on it is the form, not the `/props/:propId` page.
    renderApp("/props/new", {
      handlers: sessionHandlers({
        user: users.admin,
        flags: { "personal-props": true },
      }),
    });
    expect(await screen.findByText("New prop")).toBeInTheDocument();
    expect(screen.queryByText("Prop not found")).not.toBeInTheDocument();
  });
});

/** Routes whose example is a refusal sheet for the default mock session. */
const REFUSES = new Set([
  "/competitions/:competitionId/members",
  "/props",
  "/props/new",
]);

/**
 * Pages that have been ported print their own content instead of the
 * placeholder, so they are waited for by what they print: a level-1 heading,
 * or (for `/`, whose dashboard has none) the text of a section.
 */
const PORTED: Record<string, { heading: string } | { text: string }> = {
  "/": { text: "Recently resolved" },
  "/help": { heading: "Help" },
  "/unsubscribe": { heading: "Stop sending announcements?" },
  "/account": { heading: "Account" },
  "/competitions": { heading: "Competitions" },
  "/competitions/:competitionId": { heading: "2026 Public Season" },
  "/competitions/:competitionId/benchmarks": { heading: "2026 Public Season" },
  "/competitions/:competitionId/benchmarks/new": { heading: "New benchmark" },
  "/competitions/:competitionId/benchmarks/:benchmarkId/edit": { heading: sampleBenchmark.name },
  "/competitions/:competitionId/standings": { heading: "2026 Public Season" },
  "/competitions/:competitionId/forecast-stats": { heading: "2026 Public Season" },
  // A public competition has no roster.
  "/competitions/:competitionId/members": { heading: "No membership list" },
  "/competitions/:competitionId/props/new": { heading: "2026 Public Season" },
  "/competitions/:competitionId/scores/user/:userId": { heading: "2026 Public Season" },
  // The `personal-props` flag is off in this test's session.
  "/props": { heading: "Not available" },
  "/props/new": { heading: "Not available" },
  "/props/suggest": { heading: "Suggest a prop" },
  "/props/:propId": { heading: "I will finish the draft this month" },
  "/standalone/calibration": { heading: "Calibration" },
  "/admin": { heading: "Admin" },
  "/admin/users": { heading: "Users" },
  "/admin/users/:userId": { heading: "Olu Other" },
  "/admin/users/:userId/email": { heading: "Email Olu Other" },
  "/admin/competitions": { heading: "Competitions" },
  "/admin/announcements": { heading: "Send an announcement" },
  "/admin/feature-flags": { heading: "Feature flags" },
  "/admin/suggested-props": { heading: "Suggested props" },
  "/admin/stats": { heading: "Stats" },
  "/admin/forecast-progress": { heading: "Forecast progress" },
  "/competitions/:competitionId/props/open": { heading: "2026 Public Season" },
  "/competitions/:competitionId/props/awaiting": { heading: "2026 Public Season" },
  "/competitions/:competitionId/props/resolved": { heading: "2026 Public Season" },
  "/competitions/:competitionId/props/:propId": {
    heading: "It will rain in Chicago on Friday",
  },
  "/competitions/:competitionId/forecast": { heading: "2026 Public Season" },
};

describe("every route renders behind the mock API", () => {
  // A site admin can open all 31. Any request a page makes that no handler
  // answers fails the test (src/test/setup.ts).
  it.each(routes.map((route) => [route.path, route] as const))(
    "%s",
    async (_path, route) => {
      const { router } = renderApp(route.example, {
        handlers: [
          // On `/` a reader who owes forecasts gets a modal dialog over the
          // dashboard, which hides the shell from role queries; this check is
          // about the shell, so there the admin owes nothing.
          ...(route.path === "/"
            ? [http.get(apiPath("/props/with-forecasts"), () => HttpResponse.json([]))]
            : []),
          ...benchmarksHandlers([sampleBenchmark]),
          ...sessionHandlers({ user: users.admin }),
        ],
      });

      // The page itself, inside the shell.
      if (route.path === "/login") {
        await screen.findByRole("heading", { level: 1, name: "Sign in" });
      } else if (PORTED[route.path]) {
        const ported = PORTED[route.path];
        if ("heading" in ported) {
          await screen.findByRole("heading", { level: 1, name: ported.heading });
        } else {
          await screen.findByText(ported.text);
        }
      } else {
        await screen.findByRole("heading", { level: 1, name: route.name });
        expect(screen.getByText(route.path)).toBeInTheDocument();
      }
      expect(document.querySelector("nav.riso-nav")).not.toBeNull();
      expect(
        screen.getByRole("link", { name: "Haruspex home" }),
      ).toBeInTheDocument();

      // Where it was asked to go, and no error or refusal sheet.
      expect(
        router.state.location.pathname + router.state.location.search,
      ).toBe(route.example);
      // Three examples are refusals by design in this session: a public
      // competition has no roster, and the personal-props flag is off.
      if (!REFUSES.has(route.path)) {
        expect(document.querySelector(".hxstop")).toBeNull();
      }
    },
  );
});
