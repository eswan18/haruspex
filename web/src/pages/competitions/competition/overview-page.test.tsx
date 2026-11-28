import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { competitionMembersHandlers } from "@/mocks/competition-members";
import { forecastsHandlers } from "@/mocks/forecasts";
import { competitions, users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { scoresHandlers } from "@/mocks/scores";
import { renderApp } from "@/test/render";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
});

const hasLink = (name: string | RegExp) =>
  screen.queryByRole("link", { name }) !== null;

describe("/competitions/[competitionId]", () => {
  it("renders the overview from the default mock API", async () => {
    renderApp("/competitions/1", { handlers: sessionHandlers({ user: users.member }) });
    expect(await screen.findByRole("heading", { level: 1, name: "2026 Public Season" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Standings" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "All props" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Forecast stats" })).toHaveAttribute(
      "href",
      "/competitions/1/forecast-stats",
    );
    expect(screen.getByRole("link", { name: /All 3 open/ })).toHaveAttribute(
      "href",
      "/competitions/1/props/open",
    );
    // A public competition has no roster to link to.
    expect(hasLink("Members")).toBe(false);
    // The reader is on the board with the fixture score.
    expect(screen.getAllByText("Mel Member").length).toBeGreaterThan(0);
  });

  it("links the roster of a private competition and counts its members", async () => {
    renderApp("/competitions/2", {
      handlers: [
        ...sessionHandlers({ user: users.member }),
        ...competitionMembersHandlers({ role: "forecaster", count: 7 }),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Office Pool" });
    expect(screen.getByRole("link", { name: "Members" })).toHaveAttribute(
      "href",
      "/competitions/2/members",
    );
    expect(screen.getByText(/7 forecasters/)).toBeInTheDocument();
  });

  it("falls back to the scored field when the member count fails", async () => {
    renderApp("/competitions/2", {
      handlers: [
        failEndpoint("get", "/competitions/2/member-count", 500, "DATABASE_ERROR", "Failed to count"),
        ...sessionHandlers({ user: users.member }),
        ...competitionMembersHandlers({ role: "forecaster", count: 7 }),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Office Pool" });
    expect(screen.getByText(/2 forecasters/)).toBeInTheDocument();
  });

  describe("the way in to a new prop", () => {
    it("is offered to a site admin on a public competition", async () => {
      renderApp("/competitions/1", { handlers: sessionHandlers({ user: users.admin }) });
      await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
      expect(screen.getByRole("link", { name: "Write a prop →" })).toHaveAttribute(
        "href",
        "/competitions/1/props/new",
      );
    });

    it("is not offered to an ordinary reader of a public competition", async () => {
      renderApp("/competitions/1", { handlers: sessionHandlers({ user: users.member }) });
      await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
      expect(hasLink("Write a prop →")).toBe(false);
    });

    it("is offered to the admin of a private competition", async () => {
      renderApp("/competitions/2", {
        handlers: [
          ...sessionHandlers({ user: users.member }),
          ...competitionMembersHandlers({ role: "admin" }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Office Pool" });
      expect(screen.getByRole("link", { name: "Write a prop →" })).toHaveAttribute(
        "href",
        "/competitions/2/props/new",
      );
    });

    it("is not offered to a plain member of a private competition", async () => {
      renderApp("/competitions/2", {
        handlers: [
          ...sessionHandlers({ user: users.member }),
          ...competitionMembersHandlers({ role: "forecaster" }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Office Pool" });
      expect(hasLink("Write a prop →")).toBe(false);
    });

    it("is not offered to a site admin of a private competition they are only a member of", async () => {
      renderApp("/competitions/2", {
        handlers: [
          ...sessionHandlers({ user: users.admin }),
          ...competitionMembersHandlers({ role: "forecaster" }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Office Pool" });
      expect(hasLink("Write a prop →")).toBe(false);
    });

    it("is left out, not fatal, when the role lookup fails on a public competition", async () => {
      renderApp("/competitions/1", {
        handlers: [
          failEndpoint("get", "/competitions/1/role", 500, "DATABASE_ERROR", "Failed to get role"),
          ...sessionHandlers({ user: users.member }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
      expect(hasLink("Write a prop →")).toBe(false);
    });
  });

  it("renders an empty competition", async () => {
    renderApp("/competitions/1", {
      handlers: [
        ...sessionHandlers({ user: users.member }),
        ...forecastsHandlers({ withForecasts: [] }),
        ...scoresHandlers({
          scores: { overall_scores: [], category_scores: [], incomplete_user_ids: [] },
        }),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
    expect(screen.getByText(/Nothing has been scored yet/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /All \d+ open/ })).not.toBeInTheDocument();
  });

  describe("when the API refuses the page's own reads", () => {
    it("a 403 on the scores is a Locked sheet", async () => {
      renderApp("/competitions/1", {
        handlers: [
          failEndpoint("get", "/competitions/1/scores", 403, "UNAUTHORIZED", "Nope"),
          ...sessionHandlers({ user: users.member }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Nope" });
      expect(sheet().code).toBe("Locked");
    });

    it("a 404 on the scores is an Error sheet titled with the message", async () => {
      renderApp("/competitions/1", {
        handlers: [
          failEndpoint("get", "/competitions/1/scores", 404, "NOT_FOUND", "Competition not found"),
          ...sessionHandlers({ user: users.member }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Competition not found" });
      expect(sheet().code).toBe("Error");
    });

    it("a failed props read is an Error sheet titled with the message", async () => {
      renderApp("/competitions/1", {
        handlers: [
          failEndpoint("get", "/props/with-forecasts", 500, "DATABASE_ERROR", "Failed to fetch props"),
          ...sessionHandlers({ user: users.member }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Failed to fetch props" });
      expect(sheet().code).toBe("Error");
    });
  });

  it("asks for the reader's own forecasts of this competition", async () => {
    const seen: string[] = [];
    const { http, HttpResponse } = await import("msw");
    const { apiPath } = await import("@/mocks/handlers");
    renderApp("/competitions/1", {
      handlers: [
        http.get(apiPath("/props/with-forecasts"), ({ request }) => {
          seen.push(new URL(request.url).search);
          return HttpResponse.json([]);
        }),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: competitions.open.name });
    expect(seen).toEqual(["?user_id=2&competition_id=1"]);
    expect(within(document.body).getAllByRole("heading", { level: 2 }).length).toBeGreaterThan(0);
  });
});
