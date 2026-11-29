import { useCompetitions } from "@/api/hooks/competitions";
import { useProps } from "@/api/hooks/props";
import Link from "@/components/link";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { sheetCss } from "@/components/prop-list/sheet";
import { loading } from "@/routes/loading";

import CompetitionRow from "./competition-row";
import { statusCss } from "./competition-status-badge";
import CreateCompetitionButton from "./create-competition-button";
import { rowCss } from "./row-css";

/**
 * `/admin/competitions` (frontend.md §2.2, page 26; was
 * `app/admin/competitions/page.tsx`).
 *
 * The admin table, built the way the public list of seasons is built: one grid
 * for the whole page with `display: contents` rows, so every date and every
 * count sits under the one above it however long the list gets. What this one
 * adds is the management the public list has no business showing — the counts,
 * and a menu per row.
 *
 * The old page read the competitions and then the props one after the other
 * and threw on either failure; both are asked for at once here and either
 * failure is an error sheet.
 */
export default function AdminCompetitionsPage() {
  const competitions = useCompetitions();
  const props = useProps();
  if (competitions.isPending || props.isPending) {
    return loading.adminCompetitions;
  }
  if (competitions.error) {
    return <ApiErrorPage error={competitions.error} notFoundAsError />;
  }
  if (props.error) return <ApiErrorPage error={props.error} notFoundAsError />;

  // Count the number of props for each competition.
  const propCountsByCompetitionId = props.data.reduce(
    (acc, prop) => {
      const competitionId = prop.competition_id;
      if (competitionId === null) {
        return acc;
      }
      if (!acc[competitionId]) {
        acc[competitionId] = 0;
      }
      acc[competitionId]++;
      return acc;
    },
    {} as Record<number, number>,
  );

  // Count the number of resolved props for each competition.
  const resolvedPropCountsByCompetitionId = props.data.reduce(
    (acc, prop) => {
      const competitionId = prop.competition_id;
      // `resolution_id`: a resolved choice prop has no resolution boolean.
      if (competitionId === null || prop.resolution_id === null) {
        return acc;
      }
      if (!acc[competitionId]) {
        acc[competitionId] = 0;
      }
      acc[competitionId]++;
      return acc;
    },
    {} as Record<number, number>,
  );

  return (
    <div className="hxp">
      <style
        dangerouslySetInnerHTML={{ __html: sheetCss + statusCss + rowCss }}
      />
      <div className="col">
        <header className="masthead">
          <h1>Competitions</h1>
        </header>

        <h2 className="kicker">
          <span>
            All competitions
            <span className="aside num"> · {competitions.data.length}</span>
          </span>
          <span className="tools">
            <Link className="aside" href="/admin">
              ← Admin
            </Link>
            <CreateCompetitionButton />
          </span>
        </h2>

        {competitions.data.length === 0 ? (
          <p className="lede">No competitions yet.</p>
        ) : (
          <div className="comps">
            <div className="comphead">
              <span>Competition</span>
              <span>Forecasts due</span>
              <span>Ends</span>
              <span className="n">Props</span>
              <span className="n">Resolved</span>
              <span />
            </div>
            {competitions.data.map((competition) => (
              <CompetitionRow
                key={competition.id}
                competition={competition}
                nProps={propCountsByCompetitionId[competition.id] ?? 0}
                nResolvedProps={
                  resolvedPropCountsByCompetitionId[competition.id] ?? 0
                }
              />
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
