import { useForecasts } from "@/api/hooks/forecasts";
import { useMe } from "@/api/hooks/session";
import { isBinaryForecast } from "@/lib/binary-forecast";
import { loading } from "@/routes/loading";

import { CalibrationSheet, type CalibrationForecast } from "./calibration-sheet";

/**
 * `/standalone/calibration` (frontend.md §2.2, page 21; was
 * `app/standalone/calibration/page.tsx`).
 *
 * Every forecast the reader has made (E20 with their own id) is bucketed in
 * the browser by the old pure `computeCalibration`. As the old page did, a
 * failed read is not an error sheet: the sheet prints as if nothing had
 * resolved yet.
 */
export default function CalibrationPage() {
  const { user } = useMe();
  const query = useForecasts({ user_id: user?.id }, { enabled: user != null });

  if (user === undefined || (user && query.isPending)) return loading.calibration;

  const forecasts: CalibrationForecast[] = query.data
    ? query.data
        // Choice props carry no single probability to bucket; see
        // docs/superpowers/specs/2026-09-01-choice-props-design.md §4.4
        .filter(isBinaryForecast)
        .filter((f) => f.resolution !== null)
        .map((f) => ({
          forecast: f.forecast,
          resolvedYes: f.resolution === true,
          createdAt: new Date(f.forecast_created_at).getTime(),
          competitionId: f.competition_id,
          competitionName: f.competition_name,
        }))
    : [];

  return <CalibrationSheet forecasts={forecasts} />;
}
