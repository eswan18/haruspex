import { Pencil } from "lucide-react";
import Link from "@/components/link";
import { useBenchmarks } from "@/api/hooks/benchmarks";
import { ForecastRanges } from "./forecast-ranges";
import { BenchmarkDescription } from "./description";

const percent = new Intl.NumberFormat(undefined, {
  style: "percent",
  maximumFractionDigits: 4,
});

export function BenchmarkSection({
  cid,
  canManage,
}: {
  cid: number;
  canManage: boolean;
}) {
  const list = useBenchmarks(cid);
  const base = `/competitions/${cid}/benchmarks`;
  return (
    <section id="benchmarks" className="benchmarks">
      <h2 className="kicker">
        <span>Benchmarks</span>
        {canManage && (
          <Link className="bench-new" href={`${base}/new`}>
            New benchmark
          </Link>
        )}
      </h2>
      <p className="lede">
        Benchmarks are reference forecasts for this competition. Their mean Brier
        scores show how each approach performed on the props it forecast.
      </p>
      {list.error && <p role="alert">{list.error.message}</p>}
      {list.isPending && <p>Loading benchmarks…</p>}
      {list.data?.length === 0 && <p>No benchmarks entered.</p>}
      {list.data && list.data.length > 0 && (
        <>
          <ForecastRanges
            cid={cid}
            canManage={canManage}
            released={list.data}
          />
          <table>
            <thead>
              <tr>
                <th>Benchmark</th>
                <th>Mean Brier</th>
                <th>Scored props</th>
              </tr>
            </thead>
            <tbody>
              {list.data.map((b) => (
                <tr key={b.id}>
                  <td>
                    <div className="bench-entry">
                      {canManage && (
                        <Link
                          className="bench-edit"
                          href={`${base}/${b.id}/edit`}
                          aria-label={`Edit ${b.name}`}
                          title={`Edit ${b.name}`}
                        >
                          <Pencil size={15} aria-hidden="true" />
                        </Link>
                      )}
                      <details>
                        <summary>{b.name}</summary>
                        <BenchmarkDescription text={b.description} />
                        {b.forecasts.length === 0 && (
                          <p className="bench-empty">
                            No forecasts released yet.
                          </p>
                        )}
                        {b.forecasts.map((f) => (
                          <div className="bench-prop" key={f.prop_id}>
                            <strong>{f.prop_text}</strong>
                            <p>
                              {f.forecast == null
                                ? f.options
                                    .map(
                                      (o) =>
                                        `${o.text} ${percent.format(o.probability)}`,
                                    )
                                    .join(" · ")
                                : percent.format(f.forecast)}
                            </p>
                            {f.notes && <p className="bench-note">{f.notes}</p>}
                            {f.score != null && (
                              <small>Brier {f.score.toFixed(3)}</small>
                            )}
                          </div>
                        ))}
                      </details>
                    </div>
                  </td>
                  <td>{b.score?.toFixed(3) ?? "—"}</td>
                  <td>{b.scored}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
    </section>
  );
}
