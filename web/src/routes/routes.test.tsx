import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { users } from "@/mocks/fixtures";
import { sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

import { routes } from "./route-table";

describe("the route table", () => {
  it("has all 31 pages of frontend.md §2.1, once each", () => {
    expect(routes.map((route) => route.page).sort((a, b) => a - b)).toEqual(
      Array.from({ length: 31 }, (_, index) => index + 1),
    );
    expect(new Set(routes.map((route) => route.path)).size).toBe(31);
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
    });
  });

  it("gives literal segments precedence over the id beside them", async () => {
    // `/props/new` and `/props/suggest` sit beside `/props/:propId`, and
    // `/competitions/:id/props/new|open|...` beside `.../props/:propId`.
    renderApp("/props/new", { handlers: sessionHandlers({ user: users.admin }) });
    expect(await screen.findByText("/props/new")).toBeInTheDocument();
    expect(screen.queryByText("/props/:propId")).not.toBeInTheDocument();
  });
});

/**
 * Pages that have been ported print their own content instead of the
 * placeholder, so they are waited for by what they print: a level-1 heading,
 * or (for `/`, whose dashboard has none) the text of a section.
 */
const PORTED: Record<string, { heading: string } | { text: string }> = {
  "/": { text: "Recently resolved" },
  "/competitions": { heading: "Competitions" },
  "/competitions/:competitionId": { heading: "2026 Public Season" },
  "/competitions/:competitionId/standings": { heading: "2026 Public Season" },
  "/competitions/:competitionId/props/open": { heading: "2026 Public Season" },
  "/competitions/:competitionId/props/awaiting": { heading: "2026 Public Season" },
  "/competitions/:competitionId/props/resolved": { heading: "2026 Public Season" },
  "/competitions/:competitionId/props/:propId": {
    heading: "It will rain in Chicago on Friday",
  },
};

describe("every route renders behind the mock API", () => {
  // A site admin can open all 31. Any request a page makes that no handler
  // answers fails the test (src/test/setup.ts).
  it.each(routes.map((route) => [route.path, route] as const))(
    "%s",
    async (_path, route) => {
      const { router } = renderApp(route.example, {
        handlers: sessionHandlers({ user: users.admin }),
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
      expect(document.querySelector(".hxstop")).toBeNull();
    },
  );
});
