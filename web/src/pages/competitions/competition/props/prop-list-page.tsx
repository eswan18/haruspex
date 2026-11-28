import { usePropsWithUserForecasts } from "@/api/hooks/forecasts";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import {
  awaitingResult,
  buildPropViews,
  resolvedProps,
} from "@/components/prop-list/build-prop-views";
import { LayoutAxis } from "@/components/prop-list/layout-axis";
import { loading } from "@/routes/loading";

import { CompetitionGate, type GrantedAccess } from "../../competition-gate";

/**
 * Both settled-prop routes (was `props/prop-list-page.tsx`): `awaiting` and
 * `resolved` differ only in which bucket they draw, so they share everything
 * except that word.
 */
export function PropListPage({ bucket }: { bucket: "awaiting" | "resolved" }) {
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
  bucket: "awaiting" | "resolved";
}) {
  const { competition, user } = access;
  const props = usePropsWithUserForecasts(user.id, competition.id);

  if (props.error) return <ApiErrorPage error={props.error} notFoundAsError />;
  if (props.isPending) return loading.competition;

  const isPrivate = competition.is_private;
  const resolved = resolvedProps(props.data);
  const awaiting = awaitingResult(props.data, isPrivate, new Date());

  const showingResolved = bucket === "resolved";
  const source = showingResolved ? resolved : awaiting;

  return (
    <LayoutAxis
      props={buildPropViews({ props: source, isPrivate })}
      resolved={showingResolved}
      competitionName={competition.name}
      backHref={`/competitions/${competition.id}`}
      // Both buckets are already in hand, so the chooser can print each one's
      // size and an empty destination is visible before it is chosen.
      buckets={{
        current: bucket,
        counts: { awaiting: awaiting.length, resolved: resolved.length },
      }}
      competitionId={competition.id}
    />
  );
}
