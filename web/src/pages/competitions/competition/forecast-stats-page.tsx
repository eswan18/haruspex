import { useForecasts } from "@/api/hooks/forecasts";
import { buildForecastStats } from "@/components/forecast-stats/build-stats";
import { ForecastStats } from "@/components/forecast-stats/forecast-stats";
import { TAB_IDS, type Tab } from "@/components/forecast-stats/types";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { isBinaryForecast } from "@/lib/binary-forecast";
import { useSearchParams } from "@/lib/navigation";
import { loading } from "@/routes/loading";

import { CompetitionGate, type GrantedAccess } from "../competition-gate";

/**
 * `/competitions/:competitionId/forecast-stats` (frontend.md §2.2, page 9; was
 * `app/competitions/[competitionId]/forecast-stats/page.tsx`).
 *
 * `?view=` picks the tab (an unknown value is `divisive`). The stats are built
 * in the browser from E20 with the old pure builder, unchanged.
 */
export default function ForecastStatsPage() {
  return (
    <CompetitionGate>
      {(access) => <ForecastStatsBody access={access} />}
    </CompetitionGate>
  );
}

function ForecastStatsBody({ access }: { access: GrantedAccess }) {
  const { competition, user } = access;
  const view = useSearchParams().get("view");
  const tab: Tab = TAB_IDS.includes(view as Tab) ? (view as Tab) : "divisive";
  const forecasts = useForecasts({ competition_id: competition.id });

  if (forecasts.error) {
    return <ApiErrorPage error={forecasts.error} notFoundAsError />;
  }
  if (forecasts.isPending) return loading.competition;

  return (
    <ForecastStats
      tab={tab}
      data={buildForecastStats({
        // Choice props have no single probability to place on the axis, so
        // every reading here is over binary forecasts only.
        forecasts: forecasts.data.filter(isBinaryForecast),
        competitionId: competition.id,
        competitionName: competition.name,
        currentUserId: user.id,
      })}
    />
  );
}
