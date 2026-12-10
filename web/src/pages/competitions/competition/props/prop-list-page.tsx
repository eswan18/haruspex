import { usePropsWithUserForecasts } from "@/api/hooks/forecasts";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import {
  awaitingResult,
  buildPropViews,
  resolvedProps,
} from "@/components/prop-list/build-prop-views";
import Link from "@/components/link";
import { BucketPicker, type Bucket } from "@/components/prop-list/bucket-picker";
import { AwaitingResultsAxis } from "@/components/prop-list/layout-axis";
import { ResolvedResultsTable } from "@/components/prop-list/resolved-results-table";
import { sheetCss } from "@/components/prop-list/sheet";
import { loading } from "@/routes/loading";

import { CompetitionGate, type GrantedAccess } from "../../competition-gate";

/** The two settled-question lists share their access checks, counts, and navigation. */
export function PropListPage({ bucket }: { bucket: Bucket }) {
  return (
    <CompetitionGate>
      {(access) => <PropListBody access={access} bucket={bucket} />}
    </CompetitionGate>
  );
}

function PropListBody({
  access,
  bucket,
}: {
  access: GrantedAccess;
  bucket: Bucket;
}) {
  const { competition, user } = access;
  const props = usePropsWithUserForecasts(user.id, competition.id);

  if (props.error) return <ApiErrorPage error={props.error} notFoundAsError />;
  if (props.isPending) return loading.competition;

  const isPrivate = competition.is_private;
  const resolved = resolvedProps(props.data);
  const awaiting = awaitingResult(props.data, isPrivate, new Date());

  const showingResolved = bucket === "resolved";
  const views = buildPropViews({ props: showingResolved ? resolved : awaiting, isPrivate });
  const overview = `/competitions/${competition.id}`;

  return (
    <div className="hxp">
      <style dangerouslySetInnerHTML={{ __html: sheetCss }} />
      <div className="col">
        <header className="masthead">
          <h1><Link href={overview}>{competition.name}</Link></h1>
        </header>
        <h2 className="kicker">
          <span>
            <BucketPicker
              competitionId={competition.id}
              current={bucket}
              counts={{ awaiting: awaiting.length, resolved: resolved.length }}
            />{" "}
            <span className="aside num">· {views.length} {views.length === 1 ? "prop" : "props"}</span>
          </span>
          <Link className="aside" href={overview}>← Overview</Link>
        </h2>
        {showingResolved ? (
          <ResolvedResultsTable props={views} competitionId={competition.id} />
        ) : (
          <AwaitingResultsAxis props={views} competitionId={competition.id} />
        )}
      </div>
    </div>
  );
}
