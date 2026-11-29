import { useCompetitions } from "@/api/hooks/competitions";
import { useMe } from "@/api/hooks/session";
import {
  CompetitionsList,
  toSeasonRows,
} from "@/components/competitions-list/competitions-list";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { getCompetitionStatusFromObject } from "@/lib/competition-status";
import { loading } from "@/routes/loading";

/**
 * `/competitions` (frontend.md §2.2, page 6; was `app/competitions/page.tsx`).
 */
export default function CompetitionsPage() {
  const { user } = useMe();
  const query = useCompetitions();

  if (query.isPending) return loading.competitions;
  if (query.error) return <ApiErrorPage error={query.error} notFoundAsError />;

  // A season that has not opened is admin-only: there is nothing to forecast
  // and no scores to read.
  const visible = user?.is_admin
    ? query.data
    : query.data.filter(
        (c) => getCompetitionStatusFromObject(c) !== "upcoming",
      );

  return (
    <CompetitionsList
      seasons={toSeasonRows(visible, getCompetitionStatusFromObject)}
    />
  );
}
