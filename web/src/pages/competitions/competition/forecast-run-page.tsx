import { usePropsWithUserForecasts } from "@/api/hooks/forecasts";
import { useMe } from "@/api/hooks/session";
import { ForecastRun } from "@/components/forecast-run/forecast-run";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { loading } from "@/routes/loading";

import {
  CompetitionGate,
  useCompetitionIdParam,
  type GrantedAccess,
} from "../competition-gate";

/**
 * `/competitions/[competitionId]/forecast`: the forecasting run, the
 * competition's open props one at a time. New with the dashboard's "forecasts
 * open" notice; not in the old app. Access, loading and refusals are the
 * open-props page's.
 */
export default function ForecastRunPage() {
  const { user } = useMe();
  // Started beside the gate's reads (see `useCompetitionIdParam`).
  const props = usePropsWithUserForecasts(user?.id, useCompetitionIdParam());
  return (
    <CompetitionGate>
      {(access) => <ForecastRunBody access={access} props={props} />}
    </CompetitionGate>
  );
}

function ForecastRunBody({
  access,
  props,
}: {
  access: GrantedAccess;
  props: ReturnType<typeof usePropsWithUserForecasts>;
}) {
  const { competition } = access;

  if (props.error) return <ApiErrorPage error={props.error} notFoundAsError />;
  if (props.isPending) return loading.competition;

  return <ForecastRun competition={competition} props={props.data} />;
}
