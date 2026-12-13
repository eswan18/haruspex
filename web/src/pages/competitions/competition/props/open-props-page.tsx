import { useCurrentUserRole } from "@/api/hooks/competition-members";
import { usePropsWithUserForecasts } from "@/api/hooks/forecasts";
import { useMe } from "@/api/hooks/session";
import { OpenProps } from "@/components/open-props/open-props";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { forecastsHeldBack } from "@/lib/held-back";
import { isOpenInCompetition } from "@/lib/prop-status";
import { canCreateProps } from "@/lib/prop-write-access";
import { loading } from "@/routes/loading";

import {
  CompetitionGate,
  useCompetitionIdParam,
  type GrantedAccess,
} from "../../competition-gate";

/**
 * `/competitions/[competitionId]/props/open` (frontend.md §2.2, page 11; was
 * `props/open/page.tsx` and `open-props-page.tsx`).
 *
 * The old client wrapper existed to `router.refresh()` after a save; each row's
 * save now invalidates the queries that hold the list, so it is gone.
 */
export default function OpenPropsPage() {
  const { user } = useMe();
  const reads = useOpenPropsReads(useCompetitionIdParam(), user?.id);
  return (
    <CompetitionGate>
      {(access) => <OpenPropsBody access={access} reads={reads} />}
    </CompetitionGate>
  );
}

/** Started beside the gate's reads (see `useCompetitionIdParam`). */
function useOpenPropsReads(
  competitionId: number | undefined,
  userId: number | undefined,
) {
  return {
    props: usePropsWithUserForecasts(userId, competitionId),
    // `access.isAdmin` only consults the membership role for private
    // competitions; editing a prop is a competition-admin power in both.
    role: useCurrentUserRole(competitionId),
  };
}

function OpenPropsBody({
  access,
  reads,
}: {
  access: GrantedAccess;
  reads: ReturnType<typeof useOpenPropsReads>;
}) {
  const { competition, user } = access;
  const { props, role } = reads;

  if (props.error) return <ApiErrorPage error={props.error} notFoundAsError />;
  if (props.isPending || role.isPending) return loading.competition;

  // Open: still forecastable, by the same rule as the competition overview,
  // so a resolved or voided prop is not listed even before its deadline.
  const now = new Date();
  const open = props.data.filter((p) =>
    isOpenInCompetition(p, competition.is_private, now),
  );
  const membershipRole = role.data?.role ?? null;

  return (
    <OpenProps
      props={open}
      title={competition.name}
      backHref={`/competitions/${competition.id}`}
      newHref={
        canCreateProps({
          isPrivate: competition.is_private,
          role: membershipRole,
          isSiteAdmin: user.is_admin,
        })
          ? `/competitions/${competition.id}/props/new`
          : undefined
      }
      isAdmin={user.is_admin || membershipRole === "admin"}
      heldBack={open.some((p) => forecastsHeldBack(p, user, now))}
    />
  );
}
