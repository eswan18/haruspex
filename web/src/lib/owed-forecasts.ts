/**
 * What a reader still owes a competition: the props open for forecasting that
 * they have not forecast. Pure, so the dashboard's notice and the forecasting
 * run agree on one rule and it can be tested without rendering either.
 */
import type { Competition, PropWithUserForecast } from "@/api/types.gen";
import { getBrowserTimezone } from "@/hooks/getBrowserTimezone";

import { isOpenInCompetition } from "./prop-status";

/**
 * Whether a prop takes forecasts: open by the rule the open-props page uses,
 * and not voided (a void is settled, so `isOpenInCompetition` already says no;
 * the check is spelled out because a void wants no forecast whatever its
 * dates say).
 */
export function isOpenToForecast(
  prop: PropWithUserForecast,
  isPrivate: boolean,
  now: Date,
): boolean {
  return (
    prop.resolution_voided !== true &&
    isOpenInCompetition(prop, isPrivate, now)
  );
}

/**
 * Whether the reader owes a prop a forecast. `user_forecast_id`, not
 * `user_forecast`: the latter is null for a choice prop even once answered.
 */
export function isOwed(
  prop: PropWithUserForecast,
  isPrivate: boolean,
  now: Date,
): boolean {
  return isOpenToForecast(prop, isPrivate, now) && prop.user_forecast_id === null;
}

/** One competition's account with the reader. */
export interface Owed {
  competitionId: number;
  name: string;
  /** Open props the reader has not forecast. */
  toForecast: number;
  /** Open props in all, forecast or not. */
  open: number;
  /**
   * When the season stops taking forecasts. Null for a private competition,
   * which has no season dates and runs on each prop's own deadline.
   */
  closesAt: Date | null;
}

export function owedIn(
  competition: Pick<
    Competition,
    "id" | "name" | "is_private" | "forecasts_close_date"
  >,
  props: PropWithUserForecast[],
  now: Date,
): Owed {
  const open = props.filter((p) =>
    isOpenToForecast(p, competition.is_private, now),
  );
  return {
    competitionId: competition.id,
    name: competition.name,
    toForecast: open.filter((p) => p.user_forecast_id === null).length,
    open: open.length,
    closesAt: competition.is_private ? null : competition.forecasts_close_date,
  };
}

/**
 * The one competition the landing notice speaks for, if any is owed anything:
 * the one whose forecasts close soonest. A competition with no close date has
 * no urgency to convey, so it comes last. Ties keep the order given.
 */
export function pickNudge(accounts: readonly Owed[]): Owed | null {
  const owing = accounts.filter((a) => a.toForecast > 0);
  const at = (a: Owed) =>
    a.closesAt === null ? Infinity : new Date(a.closesAt).getTime();
  return [...owing].sort((a, b) => at(a) - at(b))[0] ?? null;
}

/**
 * Whole days until `closesAt`, floored: two hours out is 0, "today". Null when
 * there is no date.
 */
export function daysLeft(closesAt: Date | null, now: Date): number | null {
  if (closesAt === null) return null;
  return Math.floor(
    (new Date(closesAt).getTime() - now.getTime()) / 86_400_000,
  );
}

/** Where a competition's forecasting run lives. */
export const forecastRunHref = (competitionId: number) =>
  `/competitions/${competitionId}/forecast`;

/** A close date as the notice and the run print it: day and month, in the reader's timezone. */
export function shortDate(date: Date): string {
  return new Intl.DateTimeFormat(undefined, {
    day: "numeric",
    month: "short",
    timeZone: getBrowserTimezone(),
  }).format(new Date(date));
}
