import { useParams } from "react-router";

import { useCurrentUserRole } from "@/api/hooks/competition-members";
import { useForecasts } from "@/api/hooks/forecasts";
import { useProp } from "@/api/hooks/props";
import ErrorPage from "@/components/pages/error-page";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { buildField, toPropWithUserForecast } from "@/components/prop-sheet/build";
import { PropSheet } from "@/components/prop-sheet/prop-sheet";
import { forecastsHeldBack } from "@/lib/held-back";
import { getPropStatusFromProp } from "@/lib/prop-status";
import { canResolveProp } from "@/lib/prop-write-access";
import { loading } from "@/routes/loading";
import NotFound from "@/pages/not-found";

import {
  CompetitionGate,
  useCompetitionIdParam,
  type GrantedAccess,
} from "../../competition-gate";

/**
 * `/competitions/[competitionId]/props/[propId]` (frontend.md §2.2, page 15;
 * was `props/[propId]/page.tsx`). Making and changing a forecast, editing,
 * resolving and voiding all happen inside `PropSheet`.
 */
export default function CompetitionPropPage() {
  const { propId: propIdString = "" } = useParams();
  const propId = parseInt(propIdString, 10);
  const reads = usePropReads(
    useCompetitionIdParam(),
    isNaN(propId) ? undefined : propId,
  );
  // Checked before the competition gate, as the old page did.
  if (isNaN(propId)) {
    return <ErrorPage title={`Invalid prop ID '${propIdString}'`} />;
  }
  return (
    <CompetitionGate>
      {(access) => <PropBody access={access} reads={reads} />}
    </CompetitionGate>
  );
}

/** Started beside the gate's reads (see `useCompetitionIdParam`). */
function usePropReads(
  competitionId: number | undefined,
  propId: number | undefined,
) {
  return {
    propQuery: useProp(propId),
    // E20 has no id to hold back on, so an unknown prop holds it back here.
    forecastsQuery: useForecasts(
      { prop_id: propId },
      { enabled: propId !== undefined },
    ),
    role: useCurrentUserRole(competitionId),
  };
}

function PropBody({
  access,
  reads,
}: {
  access: GrantedAccess;
  reads: ReturnType<typeof usePropReads>;
}) {
  const { competition, user } = access;
  const { propQuery, forecastsQuery, role } = reads;

  if (propQuery.error) {
    return <ApiErrorPage error={propQuery.error} notFoundAsError />;
  }
  if (propQuery.isPending) return loading.competition;
  const propRow = propQuery.data;
  // A prop reached through the wrong competition is not this competition's
  // prop, whatever the reader's access to either.
  if (!propRow || propRow.competition_id !== competition.id) return <NotFound />;

  if (forecastsQuery.error) {
    return <ApiErrorPage error={forecastsQuery.error} notFoundAsError />;
  }
  if (forecastsQuery.isPending || role.isPending) return loading.competition;

  const forecasts = forecastsQuery.data;
  const membershipRole = role.data?.role ?? null;
  // `access.isAdmin` only consults the membership role for private
  // competitions; editing a prop is a competition-admin power in both.
  const isAdmin = user.is_admin || membershipRole === "admin";

  const heldBack = forecastsHeldBack(
    propRow,
    user,
    forecastsQuery.dataUpdatedAt,
  );
  const prop = toPropWithUserForecast(propRow, forecasts, user.id, heldBack);
  return (
    <PropSheet
      prop={prop}
      field={buildField(forecasts, user.id)}
      forecasterCount={new Set(forecasts.map((f) => f.user_id)).size}
      heldBack={heldBack}
      canForecast={getPropStatusFromProp(prop) === "open"}
      canEdit={isAdmin || prop.prop_user_id === user.id}
      canResolve={canResolveProp({
        userId: user.id,
        ownerId: prop.prop_user_id,
        role: membershipRole,
        isSiteAdmin: user.is_admin,
      })}
      back={{
        href: `/competitions/${competition.id}`,
        label: competition.name,
      }}
    />
  );
}
