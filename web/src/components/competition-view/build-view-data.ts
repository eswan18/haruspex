import type { Competition, CompetitionScore, PropWithUserForecast } from "@/api/types.gen";
import { seasonStateOf } from "@/components/competition-stamp/competition-stamp";
import { getCompetitionStatusFromObject } from "@/lib/competition-status";
import { rankForecasters, toForecasterScores } from "@/lib/leaderboard";
import { isOwed } from "@/lib/owed-forecasts";
import { isOpenInCompetition } from "@/lib/prop-status";
import type { CompetitionViewData } from "./types";

export function buildViewData({
  competition,
  props,
  scores,
  currentUserId,
  now,
}: {
  competition: Competition;
  props: PropWithUserForecast[];
  scores: CompetitionScore;
  currentUserId: number;
  now: Date;
}): CompetitionViewData {
  const isPrivate = competition.is_private;
  const open = props.filter((p) => isOpenInCompetition(p, isPrivate, now));
  const owed = open.filter((p) => isOwed(p, isPrivate, now));
  const resolved = props.filter((p) => p.resolution_id !== null).length;
  let nextDeadline: Date | null = null;
  for (const prop of owed) {
    const deadline = isPrivate
      ? prop.prop_forecasts_due_date
      : prop.competition_forecasts_close_date;
    if (deadline !== null && (nextDeadline === null || deadline < nextDeadline)) {
      nextDeadline = deadline;
    }
  }

  const overallScores = toForecasterScores(scores.overall_scores);
  const ranked = rankForecasters({
    overallScores,
    incompleteUserIds: scores.incomplete_user_ids,
    currentUserId,
    showIncomplete: false,
  });
  const mine = overallScores.find((s) => s.userId === currentUserId);

  return {
    id: competition.id,
    name: competition.name,
    isPrivate,
    state: seasonStateOf(getCompetitionStatusFromObject(competition, now)),
    counts: {
      open: open.length,
      toForecast: owed.length,
      unresolved: props.length - open.length - resolved,
      resolved,
    },
    nextDeadline,
    rankedCount: ranked.length,
    you: mine ? {
      rank: ranked.find((s) => s.isCurrentUser)?.rank ?? null,
      score: mine.score,
    } : null,
  };
}
