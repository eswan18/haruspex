import { useParams } from "react-router";
import { useBenchmarks } from "@/api/hooks/benchmarks";
import { usePropsWithUserForecasts } from "@/api/hooks/forecasts";
import { BenchmarkDetailsEditor } from "@/components/benchmarks/details";
import { BenchmarkEditor } from "@/components/benchmarks/editor";
import { FormSheet } from "@/components/form-sheet/form-sheet";
import { InaccessiblePage } from "@/components/inaccessible-page";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import NotFound from "@/pages/not-found";
import { loading } from "@/routes/loading";
import { CompetitionGate, type GrantedAccess } from "../competition-gate";

export default function BenchmarkPage() {
  const { benchmarkId } = useParams();
  return (
    <CompetitionGate>
      {(access) =>
        access.isAdmin ? (
          <EditorPage access={access} benchmarkId={benchmarkId} />
        ) : (
          <InaccessiblePage
            title="Unauthorized"
            message="Only competition admins can manage benchmarks."
          />
        )
      }
    </CompetitionGate>
  );
}

function EditorPage({
  access,
  benchmarkId,
}: {
  access: GrantedAccess;
  benchmarkId?: string;
}) {
  const { competition, user } = access;
  const props = usePropsWithUserForecasts(user.id, competition.id);
  const editing = benchmarkId !== undefined;
  const list = useBenchmarks(competition.id, true, { enabled: editing });
  const error = props.error ?? (editing ? list.error : null);
  if (error) return <ApiErrorPage error={error} notFoundAsError />;
  if (!props.data || (editing && !list.data)) return loading.competition;

  const benchmark = list.data?.find((b) => String(b.id) === benchmarkId);
  if (editing && !benchmark) {
    return list.isFetching ? loading.competition : <NotFound />;
  }
  return (
    <FormSheet
      title={benchmark?.name ?? "New benchmark"}
      kicker={competition.name}
      back={{
        href: `/competitions/${competition.id}/standings#benchmarks`,
        label: "Benchmarks",
      }}
    >
      {benchmark && (
        <BenchmarkDetailsEditor
          key={benchmark.id}
          cid={competition.id}
          benchmark={benchmark}
        />
      )}
      <BenchmarkEditor
        key={`${competition.id}/${benchmarkId ?? "new"}`}
        cid={competition.id}
        props={props.data}
        benchmark={benchmark}
      />
    </FormSheet>
  );
}
