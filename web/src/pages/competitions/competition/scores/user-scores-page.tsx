import { useParams } from "react-router";

import { useCompetition } from "@/api/hooks/competitions";
import { useMe } from "@/api/hooks/session";
import { useUserScoreBreakdown } from "@/api/hooks/scores";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import ErrorPage from "@/components/pages/error-page";
import {
  buildFlat,
  buildSections,
} from "@/components/user-scores/build-sections";
import { UserScores } from "@/components/user-scores/user-scores";
import { loading } from "@/routes/loading";

/**
 * `/competitions/:competitionId/scores/user/:userId` (frontend.md §2.2, page
 * 16; was `app/competitions/[competitionId]/scores/user/[userId]/page.tsx`).
 *
 * Like the old page this does NOT go through the competition gate (the old
 * page never called `competitionAccess`): it shows whatever the competition
 * read and the breakdown read allow, and either failing is an error sheet
 * titled with the API's message. `?by=all` (the flat list) is read by the
 * sheet itself.
 */
export default function UserScoresPage() {
  const { competitionId: competitionRaw = "", userId: userRaw = "" } = useParams();
  const { user: viewer } = useMe();
  const competitionId = parseInt(competitionRaw, 10);
  const userId = parseInt(userRaw, 10);
  const valid = !isNaN(competitionId) && !isNaN(userId);

  const competition = useCompetition(valid ? competitionId : undefined);
  const breakdown = useUserScoreBreakdown(
    valid ? competitionId : undefined,
    valid ? userId : undefined,
  );

  if (!valid) return <ErrorPage title="Invalid competition or user ID" />;
  if (competition.error) {
    return <ApiErrorPage error={competition.error} notFoundAsError />;
  }
  if (breakdown.error) {
    return <ApiErrorPage error={breakdown.error} notFoundAsError />;
  }
  if (!competition.data || !breakdown.data) return loading.competition;

  return (
    <UserScores
      competitionId={competitionId}
      competitionName={competition.data.name}
      userId={userId}
      userName={breakdown.data.user_name}
      isSelf={viewer?.id === userId}
      overallScore={breakdown.data.overall_score}
      forecastCount={breakdown.data.forecast_scores.length}
      sections={buildSections(breakdown.data)}
      flat={buildFlat(breakdown.data)}
    />
  );
}
