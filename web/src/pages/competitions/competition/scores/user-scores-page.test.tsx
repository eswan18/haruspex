import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { userScoreBreakdown } from "@/mocks/builders";
import { users } from "@/mocks/fixtures";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { scoresHandlers } from "@/mocks/scores";
import { renderApp } from "@/test/render";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
});

const forecast = (id: number, text: string, categoryId: number | null, score: number) => ({
  forecast_id: id,
  prop_id: id + 100,
  prop_text: text,
  category_id: categoryId,
  category_name: categoryId === 1 ? "Politics" : categoryId === 2 ? "Sports" : null,
  kind: "binary" as const,
  forecast: 0.5,
  resolution: true,
  score,
  options: [],
});

const breakdown = userScoreBreakdown({
  user_id: 3,
  user_name: "Olu Other",
  overall_score: 0.2,
  category_scores: [
    { user_id: 3, user_name: "Olu Other", category_id: 1, score: 0.3 },
    { user_id: 3, user_name: "Olu Other", category_id: 2, score: 0.1 },
  ],
  forecast_scores: [
    forecast(1, "Expensive politics call", 1, 0.5),
    forecast(2, "Cheap sports call", 2, 0.05),
    forecast(3, "Cheap politics call", 1, 0.1),
    forecast(4, "No category call", null, 0.3),
  ],
});

const world = (user = users.member, b = breakdown) => [
  ...sessionHandlers({ user }),
  ...scoresHandlers({ breakdown: b }),
];

describe("/competitions/[competitionId]/scores/user/[userId]", () => {
  it("renders from the default mock API", async () => {
    renderApp("/competitions/1/scores/user/2", { handlers: sessionHandlers({ user: users.member }) });
    expect(await screen.findByRole("heading", { level: 1, name: "2026 Public Season" })).toBeInTheDocument();
    expect(screen.getByText("Your forecasts")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "← Standings" })).toHaveAttribute("href", "/competitions/1/standings");
    expect(document.querySelector(".top-ink")).toHaveTextContent("0.120");
  });

  it("names another forecaster, and groups by category, cheapest category first", async () => {
    renderApp("/competitions/1/scores/user/3", { handlers: world() });
    await screen.findByText(/Olu Other/);
    expect(screen.queryByText("Your forecasts")).not.toBeInTheDocument();
    expect(screen.getByText(/4 resolved/)).toBeInTheDocument();
    const cats = Array.from(document.querySelectorAll("h3.cat")).map((h) => h.textContent);
    expect(cats).toEqual(["Sports0.100", "Politics0.300", "Uncategorised"]);
    // Within a category, cheapest first.
    const politics = within(screen.getByRole("heading", { name: /Politics/ }).closest("section")!);
    const links = politics.getAllByRole("link").map((l) => l.textContent);
    expect(links.indexOf("Cheap politics call")).toBeLessThan(links.indexOf("Expensive politics call"));
  });

  it("?by=all is the flat list, and the toggle keeps it in the URL without a new history entry", async () => {
    const { router } = renderApp("/competitions/1/scores/user/3", { handlers: world() });
    await screen.findByText(/Olu Other/);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "All" }));
    expect(router.state.location.search).toBe("?by=all");
    expect(document.querySelectorAll("h3.cat")).toHaveLength(0);
    await user.click(screen.getByRole("button", { name: "By category" }));
    expect(router.state.location.search).toBe("");
  });

  it("opens flat from a link", async () => {
    renderApp("/competitions/1/scores/user/3?by=all", { handlers: world() });
    await screen.findByText(/Olu Other/);
    expect(screen.getByRole("button", { name: "All" })).toHaveAttribute("aria-pressed", "true");
  });

  it("says so when nothing has resolved", async () => {
    renderApp("/competitions/1/scores/user/3", {
      handlers: world(users.member, userScoreBreakdown({ user_id: 3, forecast_scores: [], category_scores: [], overall_score: 0 })),
    });
    expect(await screen.findByText("Nothing has resolved yet, so there is nothing to score.")).toBeInTheDocument();
  });

  describe("when the API refuses", () => {
    it("ids that are not numbers are an Error sheet", async () => {
      renderApp("/competitions/1/scores/user/abc", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Invalid competition or user ID" });
      expect(sheet().code).toBe("Error");
    });

    it("a 404 for the competition is an Error sheet", async () => {
      renderApp("/competitions/99/scores/user/3", { handlers: world() });
      await screen.findByRole("heading", { level: 1, name: "Competition not found" });
      expect(sheet().code).toBe("Error");
    });

    it("a 404 on the breakdown is an Error sheet titled with the message", async () => {
      renderApp("/competitions/1/scores/user/3", {
        handlers: [failEndpoint("get", "/competitions/1/scores/users/3", 404, "NOT_FOUND", "No scores for this user"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "No scores for this user" });
      expect(sheet().code).toBe("Error");
    });

    it("a 403 on the breakdown is a Locked sheet", async () => {
      renderApp("/competitions/1/scores/user/3", {
        handlers: [failEndpoint("get", "/competitions/1/scores/users/3", 403, "UNAUTHORIZED", "Nope"), ...world()],
      });
      await screen.findByRole("heading", { level: 1, name: "Nope" });
      expect(sheet().code).toBe("Locked");
    });
  });
});
