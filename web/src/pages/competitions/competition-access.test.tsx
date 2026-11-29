import { screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { competitions, users } from "@/mocks/fixtures";
import { competitionsHandlers } from "@/mocks/competitions";
import { competitionMembersHandlers } from "@/mocks/competition-members";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { renderApp } from "@/test/render";

/*
 * competitionAccess() (frontend.md §2.0), through the overview route, which
 * is the lightest page behind the gate.
 */

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
  message: document.querySelector(".hxstop .lede")?.textContent,
});

describe("the competition gate", () => {
  it("lets a member into a public, open competition", async () => {
    renderApp("/competitions/1", { handlers: sessionHandlers({ user: users.member }) });
    expect(await screen.findByRole("heading", { level: 1, name: "2026 Public Season" })).toBeInTheDocument();
  });

  it("shows the competition's loading sheet while it decides", async () => {
    renderApp("/competitions/1", { handlers: sessionHandlers({ user: users.member }) });
    expect(await screen.findByRole("status", { name: "Loading competition" })).toBeInTheDocument();
    await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
  });

  it("refuses an id that is not a number", async () => {
    renderApp("/competitions/abc", { handlers: sessionHandlers({ user: users.member }) });
    await screen.findByRole("heading", { level: 1, name: "Invalid competition ID 'abc'" });
    expect(sheet().code).toBe("Error");
  });

  it("reads the id as parseInt did, so 1abc is competition 1", async () => {
    renderApp("/competitions/1abc", { handlers: sessionHandlers({ user: users.member }) });
    expect(await screen.findByRole("heading", { level: 1, name: "2026 Public Season" })).toBeInTheDocument();
  });

  it("a 404 for the competition is an Error sheet titled with the API's message", async () => {
    renderApp("/competitions/99", { handlers: sessionHandlers({ user: users.member }) });
    await screen.findByRole("heading", { level: 1, name: "Competition not found" });
    expect(sheet().code).toBe("Error");
  });

  it("a 403 from the API is a Locked sheet", async () => {
    renderApp("/competitions/1", {
      handlers: [
        failEndpoint("get", "/competitions/1", 403, "UNAUTHORIZED", "Not for you"),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Not for you" });
    expect(sheet().code).toBe("Locked");
  });

  it("a 401 sends the reader to sign in, then back", async () => {
    const { router } = renderApp("/competitions/1", {
      handlers: [
        failEndpoint("get", "/competitions/1", 401, "UNAUTHORIZED", "You must be logged in"),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    await waitFor(() =>
      expect(router.state.location.pathname + router.state.location.search).toBe(
        "/login?redirect=%2Fcompetitions%2F1",
      ),
    );
  });

  it("any other failure is an Error sheet titled with the message", async () => {
    renderApp("/competitions/1", {
      handlers: [
        failEndpoint("get", "/competitions/1", 500, "DATABASE_ERROR", "Failed to retrieve competition"),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Failed to retrieve competition" });
    expect(sheet().code).toBe("Error");
  });

  describe("a private competition", () => {
    it("refuses a reader with no membership role", async () => {
      renderApp("/competitions/2", {
        handlers: [
          ...sessionHandlers({ user: users.member }),
          ...competitionMembersHandlers({ role: null }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Private Competition" });
      expect(sheet()).toEqual({
        code: "Locked",
        title: "Private Competition",
        message: "You are not a member of this competition.",
      });
    });

    it("refuses a site admin who is not a member, too", async () => {
      renderApp("/competitions/2", {
        handlers: [
          ...sessionHandlers({ user: users.admin }),
          ...competitionMembersHandlers({ role: null }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Private Competition" });
    });

    it("lets a member in", async () => {
      renderApp("/competitions/2", {
        handlers: [
          ...sessionHandlers({ user: users.member }),
          ...competitionMembersHandlers({ role: "forecaster" }),
        ],
      });
      expect(await screen.findByRole("heading", { level: 1, name: "Office Pool" })).toBeInTheDocument();
    });

    it("a failed role lookup is an Error sheet titled with the message", async () => {
      renderApp("/competitions/2", {
        handlers: [
          failEndpoint("get", "/competitions/2/role", 500, "DATABASE_ERROR", "Failed to get role"),
          ...sessionHandlers({ user: users.member }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Failed to get role" });
      expect(sheet().code).toBe("Error");
    });

    it("a 403 on the role lookup is a Locked sheet", async () => {
      renderApp("/competitions/2", {
        handlers: [
          failEndpoint("get", "/competitions/2/role", 403, "UNAUTHORIZED", "Nope"),
          ...sessionHandlers({ user: users.member }),
        ],
      });
      await screen.findByRole("heading", { level: 1, name: "Nope" });
      expect(sheet().code).toBe("Locked");
    });
  });

  describe("an upcoming public competition", () => {
    it("is not available to an ordinary reader", async () => {
      renderApp("/competitions/3", { handlers: sessionHandlers({ user: users.member }) });
      await screen.findByRole("heading", { level: 1, name: "Competition Not Available" });
      expect(sheet()).toEqual({
        code: "Locked",
        title: "Competition Not Available",
        message: "This competition is not currently visible to users.",
      });
    });

    it("is open to a site admin", async () => {
      renderApp("/competitions/3", { handlers: sessionHandlers({ user: users.admin }) });
      expect(
        await screen.findByRole("heading", { level: 1, name: competitions.upcoming.name }),
      ).toBeInTheDocument();
    });

    it("is judged by the clock: once it has opened, anyone may read it", async () => {
      const opened = {
        ...competitions.upcoming,
        forecasts_open_date: new Date("2020-01-01T00:00:00Z"),
      };
      renderApp("/competitions/3", {
        handlers: [
          ...sessionHandlers({ user: users.member }),
          ...competitionsHandlers({ list: [opened] }),
        ],
      });
      expect(await screen.findByRole("heading", { level: 1, name: opened.name })).toBeInTheDocument();
    });
  });
});
