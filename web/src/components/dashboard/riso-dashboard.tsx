import { useState } from "react";

import { useCompetitions } from "@/api/hooks/competitions";
import {
  usePropsWithUserForecastsFor,
  useRecentlyResolvedForecasts,
} from "@/api/hooks/forecasts";
import { useCompetitionScoresFor } from "@/api/hooks/scores";
import type { CompetitionScore, VUser } from "@/api/types.gen";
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
 * read per season). Each season's forecast link appears when its read
 * settles. The landing notice waits for all the reads and skips failed ones.
 *
 * Scores are read only for the seasons the view lists: the Active view leaves
 * finished seasons out, so their scores are asked for when the reader picks
 * All, not on every landing. Until they are in, the Active view stays up (the
 * filter included), so the page neither blanks nor shows All half-listed. On
 * a first draw of `?show=all` the page waits for them like any other read.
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
  const finished = visible.filter((c) => seasonPhase(c, now) === "final");
  const inPlay = visible.filter((c) => seasonPhase(c, now) !== "final");

  // The view on screen. It follows the URL, except that moving to All waits
  // until the finished seasons' scores have settled.
  const [listingAll, setListingAll] = useState(showAll);

  const inPlayScores = useCompetitionScoresFor(
    inPlay.map((c) => c.id),
    { enabled: competitions.isSuccess },
  );
  const finishedScores = useCompetitionScoresFor(
    finished.map((c) => c.id),
    { enabled: competitions.isSuccess && showAll },
  );
  const finishedSettled = finishedScores.every((s) => !s.isPending);
  if (listingAll !== showAll && (!showAll || finishedSettled)) {
    setListingAll(showAll);
  }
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
    inPlayScores.every((s) => !s.isPending) &&
    (!listingAll || finishedSettled) &&
    !recently.isPending;
  if (!settled) return null;

  const scoresById = new Map<number, CompetitionScore>();
  inPlay.forEach((competition, index) => {
    const result = inPlayScores[index]?.data;
    if (result) scoresById.set(competition.id, result);
  });
  if (listingAll) {
    finished.forEach((competition, index) => {
      const result = finishedScores[index]?.data;
      if (result) scoresById.set(competition.id, result);
    });
  }

  const standings: Standing[] = [];
  visible.forEach((competition) => {
    const result = scoresById.get(competition.id);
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

  const shown = visibleSeasons(standings, listingAll);

  return (
    <>
      {/* Held until every season's read is in, so the notice cannot open on
          one season and then switch to another that closes sooner. */}
      <ForecastNudge
        owed={owedSettled ? pickNudge([...owedById.values()]) : null}
        now={now}
      />
      <DashboardView
        standings={shown}
        resolved={resolved}
        showAll={listingAll}
        // The Active view has not read the finished seasons' scores, so it
        // counts the seasons themselves.
        hiddenCount={listingAll ? 0 : finished.length}
      />
    </>
  );
}
