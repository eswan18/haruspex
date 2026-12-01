/**
 * The forecasting run's arithmetic, kept out of the component so it reads as
 * the mockup's logic class did. Pure: no React, no requests.
 */
import type { ChoiceEntryValues } from "@/components/forecast-card/choice-entry";
import type { PropKind } from "@/lib/prop-kind";
import type { PropWithUserForecast } from "@/api/types.gen";

/** Two-digit position: 4 of 45 prints "04". */
export const pad = (k: number) => String(k).padStart(2, "0");

/** 0..1 to a whole percent. */
export const toPercent = (p: number) => Math.round(p * 100);

/**
 * The first prop after `from` still to do, wrapping round the end; `from`
 * itself is looked at last. -1 when nothing is left.
 */
export function nextTodo(
  from: number,
  count: number,
  isDone: (index: number) => boolean,
): number {
  for (let k = 1; k <= count; k++) {
    const j = (from + k) % count;
    if (!isDone(j)) return j;
  }
  return -1;
}

/** What the kicker calls a prop's kind. */
export const KIND_WORD: Record<PropKind, string> = {
  binary: "Yes / No",
  one_of: "One of",
  any_of: "Any of",
};

/** A binary forecast as the run prints it: "62%". */
export const binaryLabel = (p: number) => `${toPercent(p)}%`;

/** The most options whose figures still fit on a list row, side by side. */
const FIGURES_IN_A_ROW = 3;

/**
 * A choice forecast as the run prints it. Up to three options print a figure
 * each, "50 / 30 / 20". More than that cannot fit on a row (fifteen figures
 * squeezed the claim beside them into a one-letter column), so the row says
 * how many options there are and the prop's own card shows the figures.
 */
export function choiceLabel(
  values: ChoiceEntryValues,
  optionIds: readonly number[],
): string {
  if (optionIds.length > FIGURES_IN_A_ROW) return `${optionIds.length} options`;
  return optionIds
    .map((id) => {
      const v = values[id];
      return v === null || v === undefined ? "–" : String(toPercent(v));
    })
    .join(" / ");
}

/** The line under a card after a save: "✓ 03 recorded at 62%". */
export function receipt(position: string, label: string): string {
  return /options$/.test(label)
    ? `✓ ${position} recorded`
    : `✓ ${position} recorded at ${label}`;
}

/** The reader's forecast already on the server, as the run prints it. */
export function serverLabel(prop: PropWithUserForecast): string {
  if (prop.prop_kind === "binary") {
    return prop.user_forecast === null ? "" : binaryLabel(prop.user_forecast);
  }
  const values: ChoiceEntryValues = {};
  for (const o of prop.options) values[o.option_id] = o.user_forecast;
  return choiceLabel(
    values,
    prop.options.map((o) => o.option_id),
  );
}

/**
 * A copy of `prop` whose options carry `values` as the reader's forecast, so
 * the shared choice-entry hook seeds from them.
 */
export function withChoiceValues(
  prop: PropWithUserForecast,
  values: ChoiceEntryValues,
): PropWithUserForecast {
  return {
    ...prop,
    options: prop.options.map((o) => ({
      ...o,
      user_forecast: values[o.option_id] ?? null,
    })),
  };
}

/**
 * The running total of a pick-one entry, in the mockup's words: "Total" when
 * it is exactly 100, otherwise what is left to place or how far over it is.
 */
export function totalText(sum: number): string {
  if (sum === 100) return "Total";
  return sum < 100
    ? `Total · ${100 - sum} left to place`
    : `Total · ${sum - 100} over`;
}
