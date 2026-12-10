import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { CompetitionOverview } from "./competition-overview";
import { emptyPrivateSeason, privateSeason } from "./fixtures";
import { shortDate } from "@/lib/owed-forecasts";

describe("CompetitionOverview", () => {
  it("shows forecast progress, the next deadline and the ranked reader's score", () => {
    render(<CompetitionOverview data={privateSeason} />);
    const progress = screen.getByRole("progressbar", { name: "Open questions forecast" });
    expect(progress).toHaveAttribute("max", "5");
    expect(progress).toHaveAttribute("value", "3");
    expect(screen.getByRole("link", { name: "Forecast 2 remaining" })).toHaveAttribute(
      "href", "/competitions/12/forecast",
    );
    expect(screen.getByText(shortDate(privateSeason.nextDeadline!))).toHaveAttribute(
      "datetime", privateSeason.nextDeadline!.toISOString(),
    );
    expect(screen.getByText("2nd")).toBeVisible();
    expect(screen.getByText("0.240")).toBeVisible();
    expect(screen.getByRole("link", { name: "Standings" })).toHaveAttribute(
      "href", "/competitions/12/standings",
    );
  });

  it("shows a full progress bar and leaves out the action when the reader is caught up", () => {
    render(<CompetitionOverview data={{
      ...privateSeason, counts: { ...privateSeason.counts, toForecast: 0 }, nextDeadline: null,
    }} />);
    expect(screen.getByRole("progressbar")).toHaveAttribute("value", "5");
    expect(screen.queryByRole("link", { name: /Forecast .* remaining/ })).toBeNull();
    expect(screen.queryByText("Next deadline")).toBeNull();
  });

  it.each([0, 1])("shows the reader’s partial score with %i ranked forecasters", (rankedCount) => {
    render(<CompetitionOverview data={{ ...privateSeason, rankedCount, you: { rank: null, score: 0.12 } }} />);
    expect(screen.getByText("Unranked")).toBeVisible();
    expect(screen.getByText("0.120")).toBeVisible();
    expect(screen.getByText(/haven’t forecast every prop/)).toBeVisible();
  });

  it("links a voided result even when nobody received a score", () => {
    render(<CompetitionOverview data={{
      ...emptyPrivateSeason, counts: { ...emptyPrivateSeason.counts, resolved: 1 },
    }} />);
    expect(screen.getByRole("link", { name: /Resolved questions 1/ })).toHaveAttribute(
      "href", "/competitions/13/props/resolved",
    );
    expect(screen.getByText("You don’t have a score yet.")).toBeVisible();
  });

  it("offers an authorized author the new-prop form even in an empty competition", () => {
    render(<CompetitionOverview data={emptyPrivateSeason} newPropHref="/competitions/13/props/new" />);
    expect(screen.queryByRole("link", { name: /Open questions/ })).toBeNull();
    expect(screen.getByText("No open questions.")).toBeVisible();
    expect(screen.getByRole("link", { name: "Write a prop" })).toHaveAttribute(
      "href", "/competitions/13/props/new",
    );
  });
});
