import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { benchmarksHandlers, sampleBenchmark } from "@/mocks/benchmarks";
import { categoryList } from "@/mocks/builders";
import { users } from "@/mocks/fixtures";
import { categoriesHandlers } from "@/mocks/categories";
import { failEndpoint, sessionHandlers } from "@/mocks/handlers";
import { scoresHandlers } from "@/mocks/scores";
import { renderApp } from "@/test/render";

const sheet = () => ({
  code: document.querySelector(".hxstop .top-ink")?.textContent,
  title: document.querySelector(".hxstop h1")?.textContent,
});

describe("/competitions/[competitionId]/standings", () => {
  it("renders the board from the default mock API, hiding partial forecasters", async () => {
    renderApp("/competitions/1/standings", { handlers: sessionHandlers({ user: users.member }) });
    expect(await screen.findByRole("heading", { level: 1, name: "2026 Public Season" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: /Full standings · 1 ranked/ })).toBeInTheDocument();
    expect(screen.getByText("Mel Member")).toBeInTheDocument();
    // Ada has not forecast every prop: off the board until asked for.
    expect(screen.queryByText("Ada Admin")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Show 1 partial forecaster" })).toHaveAttribute(
      "href",
      "/competitions/1/standings?showIncomplete=1",
    );
  });

  it("showIncomplete=1 lists the partial forecasters and offers the way back", async () => {
    renderApp("/competitions/1/standings?showIncomplete=1", {
      handlers: sessionHandlers({ user: users.member }),
    });
    expect(await screen.findByText("Ada Admin")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Hide partial" })).toHaveAttribute(
      "href",
      "/competitions/1/standings",
    );
  });

  it("any other value of showIncomplete is off", async () => {
    renderApp("/competitions/1/standings?showIncomplete=true", {
      handlers: sessionHandlers({ user: users.member }),
    });
    await screen.findByRole("link", { name: "Show 1 partial forecaster" });
    expect(screen.queryByText("Ada Admin")).not.toBeInTheDocument();
  });

  it("the toggle is a link that changes the page in place", async () => {
    const { router } = renderApp("/competitions/1/standings", {
      handlers: sessionHandlers({ user: users.member }),
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Show 1 partial forecaster" }));
    expect(await screen.findByText("Ada Admin")).toBeInTheDocument();
    expect(router.state.location.search).toBe("?showIncomplete=1");
    await user.click(screen.getByRole("link", { name: "Hide partial" }));
    await screen.findByRole("link", { name: "Show 1 partial forecaster" });
    expect(router.state.location.search).toBe("");
  });

  it("inserts benchmarks by score without awarding ranks, including a pending benchmark last", async () => {
    renderApp("/competitions/1/standings", {
      handlers: [
        ...sessionHandlers({ user: users.member }),
        ...benchmarksHandlers([
          { ...sampleBenchmark, id: 3, name: "Pending", score: null, scored: 0 },
          sampleBenchmark,
          { ...sampleBenchmark, id: 2, name: "Perfect", score: 0 },
        ]),
      ],
    });

    await screen.findByText("Pending");
    const rows = Array.from(document.querySelectorAll(".hxs .row"));
    expect(rows.map((row) => row.querySelector(".name")?.firstChild?.textContent))
      .toEqual(["Perfect", "Mel Member", "E2E baseline", "Pending"]);
    expect(rows.map((row) => row.querySelector(".pos")?.textContent)).toEqual(["—", "01", "—", "—"]);
    expect(rows[0].querySelector(".sc")).toHaveTextContent("0.000");
    expect(rows[2].querySelector(".flag")).toHaveTextContent(/^Benchmark$/);
    expect(rows[3].querySelector(".sc")).toHaveTextContent("—");
    expect(rows[3].querySelector(".dot")).toBeNull();
    expect(screen.getByRole("heading", { name: /Full standings · 1 ranked/ })).toBeVisible();
    expect(screen.getByRole("link", { name: "Benchmarks" })).toHaveAttribute("href", "/competitions/1/benchmarks");
    expect(screen.queryByRole("heading", { name: "Forecast ranges" })).toBeNull();
  });

  it("keeps the benchmark and partial filters independent across navigation", async () => {
    const { router } = renderApp("/competitions/1/standings", {
      handlers: [...sessionHandlers({ user: users.member }), ...benchmarksHandlers([sampleBenchmark])],
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("link", { name: "Hide benchmarks" }));
    expect(screen.queryByText(sampleBenchmark.name)).toBeNull();
    await user.click(screen.getByRole("link", { name: "Show 1 partial forecaster" }));
    expect(await screen.findByText("Ada Admin")).toBeVisible();
    expect(screen.queryByText(sampleBenchmark.name)).toBeNull();
    await user.click(screen.getByRole("link", { name: "Show benchmarks" }));
    expect(await screen.findByText(sampleBenchmark.name)).toBeVisible();
    expect(router.state.location.search).toBe("?showIncomplete=1");
    expect(screen.getByText("Ada Admin")).toBeVisible();
  });

  it("expands a forecaster's category scores", async () => {
    renderApp("/competitions/1/standings", { handlers: sessionHandlers({ user: users.member }) });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /Mel Member/ }));
    expect(await screen.findByText(categoryList[0].name)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Every forecast →" })).toHaveAttribute(
      "href",
      "/competitions/1/scores/user/2",
    );
  });

  it("renders an empty field", async () => {
    renderApp("/competitions/1/standings", {
      handlers: [
        ...sessionHandlers({ user: users.member }),
        ...scoresHandlers({
          scores: { overall_scores: [], category_scores: [], incomplete_user_ids: [] },
        }),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "2026 Public Season" });
    expect(document.querySelector(".hxs .empty")).not.toBeNull();
  });

  it("fetches the categories to name the rows", async () => {
    renderApp("/competitions/1/standings", {
      handlers: [
        ...sessionHandlers({ user: users.member }),
        ...categoriesHandlers([{ ...categoryList[0], name: "Renamed Category" }]),
      ],
    });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: /Mel Member/ }));
    expect(await screen.findByText("Renamed Category")).toBeInTheDocument();
  });

  it("a 403 on the scores is a Locked sheet", async () => {
    renderApp("/competitions/1/standings", {
      handlers: [
        failEndpoint("get", "/competitions/1/scores", 403, "UNAUTHORIZED", "Nope"),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "Nope" });
    expect(sheet().code).toBe("Locked");
  });

  it("a 404 on the categories is an Error sheet titled with the message", async () => {
    renderApp("/competitions/1/standings", {
      handlers: [
        failEndpoint("get", "/categories", 404, "NOT_FOUND", "No categories"),
        ...sessionHandlers({ user: users.member }),
      ],
    });
    await screen.findByRole("heading", { level: 1, name: "No categories" });
    expect(sheet().code).toBe("Error");
  });

  it("is refused for an upcoming competition, for an ordinary reader", async () => {
    renderApp("/competitions/3/standings", { handlers: sessionHandlers({ user: users.member }) });
    await screen.findByRole("heading", { level: 1, name: "Competition Not Available" });
  });

  it("is the Private Competition sheet for a non-member of a private one", async () => {
    renderApp("/competitions/2/standings", { handlers: sessionHandlers({ user: users.member }) });
    await screen.findByRole("heading", { level: 1, name: "Private Competition" });
  });
});
