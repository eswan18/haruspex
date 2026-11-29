import { describe, expect, it } from "vitest";

import type { UserForecastScore } from "@/api/types.gen";

import { buildFlat, buildSections } from "./build-sections";

const f = (
  id: number,
  categoryId: number | null,
  score: number | null,
  over: Partial<UserForecastScore> = {},
): UserForecastScore => ({
  forecast_id: id,
  prop_id: id + 100,
  prop_text: `prop ${id}`,
  category_id: categoryId,
  category_name: categoryId === null ? null : `cat ${categoryId}`,
  kind: "binary",
  forecast: 0.6,
  resolution: true,
  score,
  options: [],
  ...over,
});

const input = {
  forecast_scores: [f(1, 1, 0.4), f(2, 2, 0.1), f(3, 1, 0.2), f(4, null, 0.3)],
  category_scores: [
    { user_id: 1, user_name: "x", category_id: 1, score: 0.3 },
    { user_id: 1, user_name: "x", category_id: 2, score: 0.1 },
  ],
};

describe("buildSections", () => {
  it("groups by category, cheapest first at both levels, uncategorised last (no score)", () => {
    const sections = buildSections(input);
    expect(sections.map((s) => [s.label, s.score])).toEqual([
      ["cat 2", 0.1],
      ["cat 1", 0.3],
      ["Uncategorised", null],
    ]);
    expect(sections[1].props.map((p) => p.propId)).toEqual([103, 101]);
    expect(sections[1].penalties).toEqual({ 101: 0.4, 103: 0.2 });
  });

  it("draws a resolved, unvoided view with no community tick", () => {
    const [view] = buildFlat(input).props;
    expect(view).toMatchObject({
      propId: 102,
      text: "prop 2",
      yourForecast: 0.6,
      communityAverage: null,
      outcome: true,
      resolved: true,
      voided: false,
    });
  });

  it("carries a choice prop's options with their forecasts and outcomes", () => {
    const flat = buildFlat({
      forecast_scores: [
        f(9, 1, 0.2, {
          kind: "one_of",
          forecast: null,
          resolution: null,
          options: [
            { text: "Red", user_forecast: 0.7, outcome: true },
            { text: "Blue", user_forecast: 0.3, outcome: false },
          ],
        }),
      ],
    });
    expect(flat.key).toBe("all");
    expect(flat.props[0].options.map((o) => [o.text, o.yourForecast, o.outcome])).toEqual([
      ["Red", 0.7, true],
      ["Blue", 0.3, false],
    ]);
  });
});
