import { useForecasts } from "@/api/hooks/forecasts";
import { useProps } from "@/api/hooks/props";
import { buildForecastStats } from "@/components/forecast-stats/build-stats";
import { ForecastStats } from "@/components/forecast-stats/forecast-stats";
import { TAB_IDS, type Tab } from "@/components/forecast-stats/types";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { isBinaryForecast } from "@/lib/binary-forecast";
import { forecastsHeldBack } from "@/lib/held-back";
import { useSearchParams } from "@/lib/navigation";
import { loading } from "@/routes/loading";

import {
  CompetitionGate,
  useCompetitionIdParam,
  type GrantedAccess,
} from "../competition-gate";

/**
 * `/competitions/:competitionId/forecast-stats` (frontend.md §2.2, page 9; was
 * `app/competitions/[competitionId]/forecast-stats/page.tsx`).
 *
 * `?view=` picks the tab (an unknown value is `divisive`). The stats are built
 * in the browser from E20 with the old pure builder, unchanged, over the props
 * whose forecasts this reader may see: on the others E20 has only their own,
 * which is not a crowd. The competition's props (E14) are read to say how many
 * those are.
 */
export default function ForecastStatsPage() {
  const competitionId = useCompetitionIdParam();
  // Started beside the gate's reads (see `useCompetitionIdParam`). E20 has no
  // id to hold back on, so an unknown one holds it back here.
  const forecasts = useForecasts(
    { competition_id: competitionId },
    { enabled: competitionId !== undefined },
  );
  const props = useProps(
    { competition_id: competitionId },
    { enabled: competitionId !== undefined },
  );
  return (
    <CompetitionGate>
      {(access) => (
        <ForecastStatsBody access={access} forecasts={forecasts} props={props} />
      )}
    </CompetitionGate>
  );
}

function ForecastStatsBody({
  access,
  forecasts,
  props,
}: {
  access: GrantedAccess;
  forecasts: ReturnType<typeof useForecasts>;
  props: ReturnType<typeof useProps>;
}) {
  const { competition, user } = access;
  const view = useSearchParams().get("view");
  const tab: Tab = TAB_IDS.includes(view as Tab) ? (view as Tab) : "divisive";

  if (forecasts.error) {
    return <ApiErrorPage error={forecasts.error} notFoundAsError />;
  }
  if (props.error) return <ApiErrorPage error={props.error} notFoundAsError />;
  if (forecasts.isPending || props.isPending) return loading.competition;
  const at = forecasts.dataUpdatedAt;

  return (
    <ForecastStats
      tab={tab}
      data={buildForecastStats({
        // Choice props have no single probability to place on the axis, so
        // every reading here is over binary forecasts only.
        forecasts: forecasts.data
          .filter(isBinaryForecast)
          .filter((f) => !forecastsHeldBack(f, user, at)),
        heldBackCount: props.data.filter(
          (p) => p.prop_kind === "binary" && forecastsHeldBack(p, user, at),
        ).length,
        competitionId: competition.id,
        competitionName: competition.name,
        currentUserId: user.id,
      })}
    />
  );
}
