import { usePropsWithUserForecasts } from "@/api/hooks/forecasts";
import { ForecastRun } from "@/components/forecast-run/forecast-run";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { loading } from "@/routes/loading";

import { CompetitionGate, type GrantedAccess } from "../competition-gate";

/**
 * `/competitions/[competitionId]/forecast`: the forecasting run, the
 * competition's open props one at a time. New with the dashboard's "forecasts
 * open" notice; not in the old app. Access, loading and refusals are the
 * open-props page's.
 */
export default function ForecastRunPage() {
  return (
    <CompetitionGate>
      {(access) => <ForecastRunBody access={access} />}
    </CompetitionGate>
  );
}

function ForecastRunBody({ access }: { access: GrantedAccess }) {
  const { competition, user } = access;
  const props = usePropsWithUserForecasts(user.id, competition.id);

  if (props.error) return <ApiErrorPage error={props.error} notFoundAsError />;
  if (props.isPending) return loading.competition;

  return <ForecastRun competition={competition} props={props.data} />;
}
