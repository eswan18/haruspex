import { useParams } from "react-router";

import { useCurrentUserRole } from "@/api/hooks/competition-members";
import { useForecasts } from "@/api/hooks/forecasts";
import { useProp } from "@/api/hooks/props";
import { useMe } from "@/api/hooks/session";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import ErrorPage from "@/components/pages/error-page";
import {
  buildField,
  toPropWithUserForecast,
} from "@/components/prop-sheet/build";
import { PropSheet } from "@/components/prop-sheet/prop-sheet";
import { forecastsHeldBack } from "@/lib/held-back";
import { getPropStatusFromProp } from "@/lib/prop-status";
import { canResolveProp } from "@/lib/prop-write-access";
import { loading } from "@/routes/loading";

/**
 * `/props/:propId` (frontend.md §2.2, page 20; was `app/props/[propId]/page.tsx`).
 *
 * A prop outside any competition's address: a personal prop, or one reached
 * by id alone. Unlike the competition route it does not check the prop
 * belongs to a competition. Reads the prop, its forecasts and (when the prop
 * has a competition) the reader's role there; making and changing a forecast,
 * editing, resolving and voiding all happen inside `PropSheet`.
 */
export default function PropPage() {
  const { propId: propIdString = "" } = useParams();
  const propId = parseInt(propIdString, 10);
  const { user } = useMe();
  const valid = !isNaN(propId);

  const propQuery = useProp(valid ? propId : undefined);
  const forecastsQuery = useForecasts(
    { prop_id: propId },
    { enabled: valid && propQuery.isSuccess },
  );
  const competitionId = propQuery.data?.competition_id ?? undefined;
  const role = useCurrentUserRole(competitionId, {
    enabled: forecastsQuery.isSuccess,
  });

  if (!valid) return <ErrorPage title={`Invalid prop ID '${propIdString}'`} />;
  if (propQuery.error) {
    return <ApiErrorPage error={propQuery.error} notFoundAsError />;
  }
  if (propQuery.isPending || !user) return loading.props;
  const propRow = propQuery.data;
  if (!propRow) return <ErrorPage title="Prop not found" />;

  if (forecastsQuery.error) {
    return <ApiErrorPage error={forecastsQuery.error} notFoundAsError />;
  }
  // Editing a prop is a competition-admin power as well as a system-admin one,
  // so the prop's competition decides it when it has one. A failed role read
  // is "not an admin", as it was.
  const needsRole = competitionId !== undefined;
  if (forecastsQuery.isPending || (needsRole && role.isPending)) {
    return loading.props;
  }
  const forecasts = forecastsQuery.data;
  const isCompetitionAdmin = needsRole && role.data?.role === "admin";

  // Nobody but its owner forecasts a personal prop, so its field is whole.
  const heldBack =
    propRow.prop_user_id !== user.id &&
    forecastsHeldBack(propRow, user, forecastsQuery.dataUpdatedAt);
  const prop = toPropWithUserForecast(propRow, forecasts, user.id, heldBack);
  return (
    <PropSheet
      prop={prop}
      field={buildField(forecasts, user.id)}
      forecasterCount={new Set(forecasts.map((f) => f.user_id)).size}
      heldBack={heldBack}
      canForecast={getPropStatusFromProp(prop) === "open"}
      canEdit={
        user.is_admin || isCompetitionAdmin || prop.prop_user_id === user.id
      }
      canResolve={canResolveProp({
        userId: user.id,
        ownerId: prop.prop_user_id,
        role: isCompetitionAdmin ? "admin" : null,
        isSiteAdmin: user.is_admin,
      })}
      back={
        prop.competition_id !== null && prop.competition_name
          ? {
              href: `/competitions/${prop.competition_id}`,
              label: prop.competition_name,
            }
          : // A prop of your own came from your own list; anyone else's
            // ownerless prop belongs to no list you could return to.
            prop.prop_user_id === user.id
            ? { href: "/props", label: "Your props" }
            : undefined
      }
    />
  );
}
