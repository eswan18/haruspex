import { useCompetitions } from "@/api/hooks/competitions";
import {
  usePropsWithUserForecastsFor,
  useRecentlyResolvedForecasts,
} from "@/api/hooks/forecasts";
import { useCompetitionScoresFor } from "@/api/hooks/scores";
import type { VUser } from "@/api/types.gen";
import { isBinaryForecast } from "@/lib/binary-forecast";
import { getCompetitionStatusFromObject } from "@/lib/competition-status";
import { useSearchParams } from "@/lib/navigation";
import { owedIn, pickNudge, type Owed } from "@/lib/owed-forecasts";

import { buildStanding, seasonPhase } from "./build-standing";
import {
  DashboardView,
  type ResolvedItem,
  type Standing,
} from "./dashboard-view";
import { ForecastNudge } from "./forecast-nudge";
import { SHOW_PARAM, visibleSeasons, wantsAll } from "./visible-seasons";

/**
 * Data for the signed-in dashboard (was a server component). Presentation
 * lives in dashboard-view.tsx, which takes plain data so it can be rendered
 * from fixtures.
 *
 * Nothing is drawn until every read has settled, as the old page streamed
 * nothing until its server work was done. A read that failed is not an error
 * here either: no competitions, a season whose scores failed, or no recent
 * forecasts each just leave that part empty.
 *
 * The one exception is what the reader still owes each live season (one props
 * read per season). The page does not wait for it: each season's "to forecast"
 * line appears when its read settles, and the landing notice once they all
 * have. A failed read just leaves its season out of both.
 */
export function RisoDashboard({ user }: { user: VUser }) {
  const searchParams = useSearchParams();
  const showAll = wantsAll({
    [SHOW_PARAM]: searchParams.get(SHOW_PARAM) ?? undefined,
  });

  // One clock for the whole render, so two seasons can't disagree about now.
  const now = new Date();

  const competitions = useCompetitions();
  const visible = (competitions.data ?? []).filter(
    (c) => getCompetitionStatusFromObject(c, now) !== "upcoming",
  );
  const scores = useCompetitionScoresFor(
    visible.map((c) => c.id),
    { enabled: competitions.isSuccess },
  );
  const recently = useRecentlyResolvedForecasts(user.id, 4);

  // Only a season taking forecasts can be owed one.
  const live = visible.filter((c) => seasonPhase(c, now) === "live");
  const liveProps = usePropsWithUserForecastsFor(
    user.id,
    live.map((c) => c.id),
    { enabled: competitions.isSuccess },
  );
  const owedById = new Map<number, Owed>();
  live.forEach((competition, index) => {
    const rows = liveProps[index]?.data;
    if (rows) owedById.set(competition.id, owedIn(competition, rows, now));
  });
  const owedSettled = liveProps.every((q) => !q.isPending);

  const settled =
    !competitions.isPending &&
    scores.every((s) => !s.isPending) &&
    !recently.isPending;
  if (!settled) return null;

  const standings: Standing[] = [];
  visible.forEach((competition, index) => {
    const result = scores[index]?.data;
    if (!result) return;
    standings.push({
      ...buildStanding({
        competition,
        scores: result,
        currentUserId: user.id,
        now,
      }),
      owed: owedById.get(competition.id),
    });
  });

  // Choice props render as binary only for now, matching the old dashboard.
  const resolved: ResolvedItem[] = (recently.data ?? [])
    .filter(isBinaryForecast)
    .map((f) => ({
      forecastId: f.forecast_id,
      propId: f.prop_id,
      propText: f.prop_text,
      forecast: f.forecast,
      resolution: f.resolution!,
    }));

  const shown = visibleSeasons(standings, showAll);

  return (
    <>
      {/* Held until every season's read is in, so the notice cannot open on
          one season and then switch to another that closes sooner. Before the
          view because, once the dialog has been put away, it is a band across
          the top of the dashboard. */}
      <ForecastNudge
        owed={owedSettled ? pickNudge([...owedById.values()]) : null}
        now={now}
      />
      <DashboardView
        standings={shown}
        resolved={resolved}
        showAll={showAll}
        hiddenCount={standings.length - shown.length}
      />
    </>
  );
}
