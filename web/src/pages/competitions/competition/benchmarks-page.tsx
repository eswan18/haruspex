import { BenchmarkSection } from "@/components/benchmarks/section";
import Link from "@/components/link";
import { sheetCss } from "@/components/prop-list/sheet";
import { CompetitionGate } from "../competition-gate";

export default function BenchmarksPage() {
  return (
    <CompetitionGate>
      {({ competition, isAdmin }) => (
        <main className="hxp">
          <style dangerouslySetInnerHTML={{ __html: sheetCss }} />
          <div className="col">
            <header className="masthead">
              <h1>
                <Link href={`/competitions/${competition.id}`}>{competition.name}</Link>
              </h1>
              <div className="meta mono">
                <Link href={`/competitions/${competition.id}/standings`}>← Standings</Link>
              </div>
            </header>
            <BenchmarkSection key={competition.id} cid={competition.id} canManage={isAdmin} />
          </div>
        </main>
      )}
    </CompetitionGate>
  );
}
