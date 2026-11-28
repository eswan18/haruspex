import { useCurrentUserRole } from "@/api/hooks/competition-members";
import { usePropsWithUserForecasts } from "@/api/hooks/forecasts";
import { OpenProps } from "@/components/open-props/open-props";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { isOpenInCompetition } from "@/lib/prop-status";
import { canCreateProps } from "@/lib/prop-write-access";
import { loading } from "@/routes/loading";

import { CompetitionGate, type GrantedAccess } from "../../competition-gate";

/**
 * `/competitions/[competitionId]/props/open` (frontend.md §2.2, page 11; was
 * `props/open/page.tsx` and `open-props-page.tsx`).
 *
 * The old client wrapper existed to `router.refresh()` after a save; each row's
 * save now invalidates the queries that hold the list, so it is gone.
 */
export default function OpenPropsPage() {
  return (
    <CompetitionGate>
      {(access) => <OpenPropsBody access={access} />}
    </CompetitionGate>
  );
}

function OpenPropsBody({ access }: { access: GrantedAccess }) {
  const { competition, user } = access;
  const props = usePropsWithUserForecasts(user.id, competition.id);
  // `access.isAdmin` only consults the membership role for private
  // competitions; editing a prop is a competition-admin power in both.
  const role = useCurrentUserRole(competition.id);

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
    />
  );
}
