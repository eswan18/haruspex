import type { UserCategoryScore, UserForecastScore } from "@/api/types.gen";
import type { PropKind, PropView } from "@/components/prop-list/types";
import type { ScoreSection } from "./user-scores";

/** One resolved forecast, in the shape the shared axis draws. */
function toPropView(f: UserForecastScore): PropView {
  return {
    propId: f.prop_id,
    text: f.prop_text,
    category: f.category_name,
    kind: f.kind as PropKind,
    yourForecast: f.forecast,
    // This endpoint carries no community average, so no field tick is drawn.
    communityAverage: null,
    outcome: f.resolution,
    options: f.options.map((o, i) => ({
      optionId: i,
      text: o.text,
      yourForecast: o.user_forecast,
      communityAverage: null,
      outcome: o.outcome,
    })),
    resolved: true,
    // Only scored forecasts reach this sheet, and a void is scored for nobody.
    voided: false,
    closedAt: null,
  };
}

/**
 * Group a forecaster's resolved forecasts into category sections.
 *
 * Cheapest first, at both levels: the sheet reads as a run of forecasts that
 * cost almost nothing, ending in the ones that hurt — which puts the worst
 * calls where the eye stops rather than where it starts.
 */
export function buildSections({
  forecast_scores,
  category_scores,
}: {
  forecast_scores: UserForecastScore[];
  category_scores: UserCategoryScore[];
}): ScoreSection[] {
  const byCategory = new Map<string, UserForecastScore[]>();
  for (const f of forecast_scores) {
    const key = f.category_id === null ? "uncategorised" : String(f.category_id);
    const bucket = byCategory.get(key);
    if (bucket) bucket.push(f);
    else byCategory.set(key, [f]);
  }

  const scoreOf = new Map(
    category_scores.map((cs) => [String(cs.category_id), cs.score]),
  );
  const labelOf = new Map(
    forecast_scores
      .filter((f) => f.category_id !== null)
      .map((f) => [String(f.category_id), f.category_name ?? "Uncategorised"]),
  );

  return [...byCategory.entries()]
    .map(([key, forecasts]): ScoreSection => {
      const sorted = [...forecasts].sort(
        (a, b) => (a.score ?? 0) - (b.score ?? 0),
      );
      return {
        key,
        label:
          key === "uncategorised"
            ? "Uncategorised"
            : (labelOf.get(key) ?? "Uncategorised"),
        score: scoreOf.get(key) ?? null,
        props: sorted.map(toPropView),
        penalties: Object.fromEntries(
          forecasts.map((f) => [f.prop_id, f.score]),
        ),
      };
    })
    .sort((a, b) => (a.score ?? Infinity) - (b.score ?? Infinity));
}

/** Every forecast on one list, cheapest first, with no category breaks. */
export function buildFlat({
  forecast_scores,
}: {
  forecast_scores: UserForecastScore[];
}): ScoreSection {
  const sorted = [...forecast_scores].sort(
    (a, b) => (a.score ?? 0) - (b.score ?? 0),
  );
  return {
    key: "all",
    label: "",
    score: null,
    props: sorted.map(toPropView),
    penalties: Object.fromEntries(
      forecast_scores.map((f) => [f.prop_id, f.score]),
    ),
  };
}
