import { BenchmarkSection } from "@/components/benchmarks/section";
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

  if (scores.error) return <ApiErrorPage error={scores.error} notFoundAsError />;
  if (categories.error) {
    return <ApiErrorPage error={categories.error} notFoundAsError />;
  }
  if (scores.isPending || categories.isPending) return loading.competition;

  // A filter over the page's own content, not navigation, so this one stays a
  // query param. Exactly "1" turns it on.
  const showIncomplete = searchParams.get("showIncomplete") === "1";

  return (
    <Standings
      scores={scores.data}
      categories={categories.data}
      competitionId={competition.id}
      competitionName={competition.name}
      currentUserId={user.id}
      showIncomplete={showIncomplete}
      toggleHref={
        showIncomplete
          ? `/competitions/${competition.id}/standings`
          : `/competitions/${competition.id}/standings?showIncomplete=1`
      }
    >
      <BenchmarkSection key={competition.id} cid={competition.id} uid={user.id} canManage={access.isAdmin} />
    </Standings>
  );
}
