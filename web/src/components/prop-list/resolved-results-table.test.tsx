import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { resolvedFixture } from "./fixtures";
import { ResolvedResultsTable } from "./resolved-results-table";
import type { PropKind } from "./types";

describe("resolved results table", () => {
  it("distinguishes 0% from a missing forecast and a void from a No", async () => {
    const user = userEvent.setup();
    const [binary] = resolvedFixture;
    const voided = {
      ...binary, propId: 2, text: "Voided question", voided: true, outcome: null, yourForecast: null,
    };
    render(<ResolvedResultsTable props={[{ ...binary, yourForecast: 0 }, voided]} competitionId={8} />);

    const binaryRow = screen.getByRole("row", { name: /0% No$/ });
    expect(within(binaryRow).getByRole("cell", { name: "0%" })).toBeVisible();
    const voidedRow = screen.getByRole("row", { name: /No forecast Voided$/ });
    expect(within(voidedRow).getByRole("link", { name: voided.text })).toHaveAttribute("href", "/competitions/8/props/2");
    expect(screen.queryByText("Brier penalty")).toBeNull();

    await user.click(screen.getByRole("checkbox", { name: "Show scoring details" }));
    expect(screen.getByText("0.000")).toBeVisible();
    expect(screen.getByText("Not scored")).toBeVisible();
    expect(within(voidedRow).getByText("Voided")).toBeVisible();
  });

  it.each<[PropKind, string, string]>([
    ["one_of", "Claude", "0.198"],
    ["any_of", "Databricks", "0.074"],
  ])("pairs each %s option with its forecast and scores the question once", async (kind, winningOption, score) => {
    const user = userEvent.setup();
    const question = resolvedFixture.find((prop) => prop.kind === kind)!;
    render(<ResolvedResultsTable props={[question]} competitionId={8} />);
    const row = screen.getByRole("row", { name: new RegExp(winningOption) });
    expect(within(row).getByText("Yes")).toBeVisible();
    for (const option of question.options) {
      const cells = within(screen.getByRole("row", { name: new RegExp(option.text) }));
      expect(cells.getByRole("cell", { name: Math.round(option.yourForecast! * 100) + "%" })).toBeVisible();
      expect(cells.getByRole("cell", { name: option.outcome ? "Yes" : "No" })).toBeVisible();
    }
    expect(screen.getByRole("link", { name: question.text })).toHaveAttribute(
      "href", `/competitions/8/props/${question.propId}`,
    );

    const toggle = screen.getByRole("checkbox", { name: "Show scoring details" });
    await user.click(toggle);
    expect(screen.getAllByText("Field average")).toHaveLength(question.options.length);
    expect(screen.getByText("Question Brier penalty")).toBeVisible();
    expect(screen.getByText(score)).toBeVisible();
    await user.click(toggle);
    expect(screen.queryByText("Question Brier penalty")).toBeNull();
  });
});
