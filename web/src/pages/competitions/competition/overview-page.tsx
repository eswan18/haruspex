import { useCurrentUserRole, useMemberCount } from "@/api/hooks/competition-members";
import { useCompetitionScores } from "@/api/hooks/scores";
import { usePropsWithUserForecasts } from "@/api/hooks/forecasts";
import { buildViewData } from "@/components/competition-view/build-view-data";
import { CompetitionOverview } from "@/components/competition-view/competition-overview";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { canCreateProps } from "@/lib/prop-write-access";
import { loading } from "@/routes/loading";

import { CompetitionGate, type GrantedAccess } from "../competition-gate";

/**
 * `/competitions/[competitionId]` (frontend.md §2.2, page 7; was
 * `app/competitions/[competitionId]/page.tsx`).
 */
export default function CompetitionOverviewPage() {
  return (
    <CompetitionGate>
      {(access) => <OverviewBody access={access} />}
    </CompetitionGate>
  );
}

function OverviewBody({ access }: { access: GrantedAccess }) {
  const { competition, user } = access;
  const competitionId = competition.id;

  const scores = useCompetitionScores(competitionId);
  const props = usePropsWithUserForecasts(user.id, competitionId);
  const memberCount = useMemberCount(competitionId, {
    enabled: competition.is_private,
  });
  // `access.isAdmin` consults the membership role only for private
  // competitions; writing a prop is a competition-admin power in one and a
  // site-admin power in the other, so ask for the role itself.
  const role = useCurrentUserRole(competitionId);

  // Scores or props failing is a refusal; the optional member count can arrive later.
  if (scores.error) return <ApiErrorPage error={scores.error} notFoundAsError />;
  if (props.error) return <ApiErrorPage error={props.error} notFoundAsError />;
  if (scores.isPending || props.isPending || role.isPending) {
    return loading.competition;
  }

  const data = buildViewData({
    competition,
    props: props.data,
    scores: scores.data,
    currentUserId: user.id,
    now: new Date(),
  });

  // The same rule the new-prop route enforces, asked here so the overview can
  // offer the way in. It is the overview's job because every other link to that
  // form sits behind a non-empty prop list, which a new competition has not got.
  const canWriteProps = canCreateProps({
    isPrivate: competition.is_private,
    role: role.data?.role ?? null,
    isSiteAdmin: user.is_admin,
  });

  return (
    <CompetitionOverview
      data={data}
      memberCount={memberCount.data?.count}
      newPropHref={
        canWriteProps
          ? `/competitions/${competitionId}/props/new`
          : undefined
      }
    />
  );
}
