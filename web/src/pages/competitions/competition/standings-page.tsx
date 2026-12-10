import { useBenchmarks } from "@/api/hooks/benchmarks";
import { useCategories } from "@/api/hooks/categories";
import { useCompetitionScores } from "@/api/hooks/scores";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { Standings } from "@/components/standings/standings";
import { useSearchParams } from "@/lib/navigation";
import { loading } from "@/routes/loading";

import { CompetitionGate, type GrantedAccess } from "../competition-gate";

/**
 * `/competitions/[competitionId]/standings` (frontend.md §2.2, page 8; was
 * `app/competitions/[competitionId]/standings/page.tsx`).
 */
export default function StandingsPage() {
  return (
    <CompetitionGate>
      {(access) => <StandingsBody access={access} />}
    </CompetitionGate>
  );
}

function StandingsBody({ access }: { access: GrantedAccess }) {
  const { competition, user } = access;
  const scores = useCompetitionScores(competition.id);
  const categories = useCategories();
  const searchParams = useSearchParams();

  const showIncomplete = searchParams.get("showIncomplete") === "1";
  const hideBenchmarks = searchParams.get("hideBenchmarks") === "1";
  const benchmarks = useBenchmarks(competition.id, false, {
    enabled: !hideBenchmarks,
  });

  if (scores.error) return <ApiErrorPage error={scores.error} notFoundAsError />;
  if (categories.error) {
    return <ApiErrorPage error={categories.error} notFoundAsError />;
  }
  if (scores.isPending || categories.isPending) return loading.competition;

  const toggleHref = (param: string, active: boolean) => {
    const next = new URLSearchParams(searchParams);
    if (active) next.delete(param);
    else next.set(param, "1");
    return `/competitions/${competition.id}/standings${next.size ? `?${next}` : ""}`;
  };

  return (
    <Standings
      scores={scores.data}
      categories={categories.data}
      competitionId={competition.id}
      competitionName={competition.name}
      currentUserId={user.id}
      showIncomplete={showIncomplete}
      partialHref={toggleHref("showIncomplete", showIncomplete)}
      benchmarks={benchmarks.data ?? []}
      hideBenchmarks={hideBenchmarks}
      benchmarkHref={toggleHref("hideBenchmarks", hideBenchmarks)}
      benchmarkError={!hideBenchmarks && benchmarks.isError}
    />
  );
}
