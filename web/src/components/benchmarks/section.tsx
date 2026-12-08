import { useState } from "react";
import { useBenchmarks } from "@/api/hooks/benchmarks";
import { BenchmarkEditor } from "./editor";
import "./benchmarks.css";

const percent = new Intl.NumberFormat(undefined, {
  style: "percent",
  maximumFractionDigits: 4,
});

export function BenchmarkSection({
  cid,
  uid,
  canManage,
}: {
  cid: number;
  uid: number;
  canManage: boolean;
}) {
  const list = useBenchmarks(cid);
  const [editing, setEditing] = useState(false);
  return (
    <section id="benchmarks" className="benchmarks">
      <h2 className="kicker">Benchmarks</h2>
      {list.error && <p role="alert">{list.error.message}</p>}
      {list.isPending && <p>Loading benchmarks…</p>}
      {list.data?.length === 0 && <p>No benchmarks entered.</p>}
      {list.data && list.data.length > 0 && (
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
                  <details>
                    <summary>{b.name}</summary>
                    <p>{b.description}</p>
                    {b.forecasts.length === 0 && (
                      <p>No forecasts released yet.</p>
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
                </td>
                <td>{b.score?.toFixed(3) ?? "—"}</td>
                <td>{b.scored}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {canManage && (
        <>
          <button
            type="button"
            aria-expanded={editing}
            onClick={() => setEditing(!editing)}
          >
            {editing ? "Close editor" : "Manage benchmarks"}
          </button>
          {editing && <BenchmarkEditor cid={cid} uid={uid} />}
        </>
      )}
    </section>
  );
}
