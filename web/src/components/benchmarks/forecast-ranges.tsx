import { useMemo, useRef, useState } from "react";
import { useBenchmarks } from "@/api/hooks/benchmarks";
import type { Benchmark } from "@/api/types.gen";
import "./forecast-ranges.css";

const percent = new Intl.NumberFormat(undefined, {
  style: "percent",
  maximumFractionDigits: 4,
});
const meanPercent = new Intl.NumberFormat(undefined, {
  style: "percent",
  maximumFractionDigits: 1,
});
const points = new Intl.NumberFormat(undefined, { maximumFractionDigits: 4 });

type RangeRow = {
  key: string;
  label: string;
  estimates: Map<number, number>;
};

function collectRanges(benchmarks: Benchmark[]) {
  const rows = new Map<string, RangeRow>();
  for (const benchmark of benchmarks) {
    for (const forecast of benchmark.forecasts) {
      function add(key: string, label: string, value: number) {
        const row = rows.get(key) ?? {
          key,
          label,
          estimates: new Map<number, number>(),
        };
        row.estimates.set(benchmark.id, value);
        rows.set(key, row);
      }
      if (forecast.forecast !== null) {
        add(String(forecast.prop_id), forecast.prop_text, forecast.forecast);
      } else {
        for (const option of forecast.options) {
          add(
            `${forecast.prop_id}/${option.option_id}`,
            `${forecast.prop_text} · ${option.text}`,
            option.probability,
          );
        }
      }
    }
  }
  return [...rows.values()]
    .map((row) => {
      const values = [...row.estimates.values()];
      const low = Math.min(...values);
      const high = Math.max(...values);
      const mean = values.reduce((a, b) => a + b, 0) / values.length;
      const sd = Math.sqrt(
        values.reduce((sum, v) => sum + (v - mean) ** 2, 0) / values.length,
      );
      return {
        ...row,
        low,
        high,
        mean,
        sd,
        gap: values.length > 1 ? high - low : null,
      };
    })
    .sort(
      (a, b) => (b.gap ?? -1) - (a.gap ?? -1) || a.label.localeCompare(b.label),
    );
}

function Marker({ index, value }: { index: number; value?: number }) {
  return (
    <i
      aria-hidden="true"
      className="br-mark"
      data-series={index % 6}
      style={
        value === undefined
          ? undefined
          : { left: percentPosition(value), top: index % 6 < 3 ? "35%" : "65%" }
      }
    />
  );
}

function percentPosition(value: number) {
  return `${value * 100}%`;
}

function RangeChart({ benchmarks }: { benchmarks: Benchmark[] }) {
  const rows = useMemo(() => collectRanges(benchmarks), [benchmarks]);
  const [key, setKey] = useState("");
  const buttons = useRef(new Map<string, HTMLButtonElement>());
  const selected = rows.find((row) => row.key === key) ?? rows[0];
  if (!selected)
    return (
      <p className="br-caption">
        Forecast ranges will appear when estimates are available.
      </p>
    );
  return (
    <>
      <p className="br-caption">
        Widest differences first · Gap in percentage points
      </p>
      <ul className="br-legend" aria-label="Benchmarks">
        {benchmarks.map((b, i) => (
          <li key={b.id}>
            <Marker index={i} />
            {b.name}
          </li>
        ))}
      </ul>
      <div className="br-header br-grid" aria-hidden="true">
        <span>Prop / option</span>
        <span className="br-scale">
          <span>0%</span>
          <span>50%</span>
          <span>100%</span>
        </span>
        <span>Gap</span>
      </div>
      <div className="br-scroll">
        {rows.map((row) => (
          <button
            type="button"
            className="br-row br-grid"
            key={row.key}
            ref={(el) => {
              if (el) buttons.current.set(row.key, el);
              else buttons.current.delete(row.key);
            }}
            aria-pressed={row === selected}
            onFocus={() => setKey(row.key)}
            onClick={() => setKey(row.key)}
            onPointerMove={(e) => {
              if (e.pointerType === "mouse") setKey(row.key);
            }}
          >
            <span>{row.label}</span>
            <span className="br-track" aria-hidden="true">
              <i
                className="br-line"
                style={{
                  left: percentPosition(row.low),
                  width: percentPosition(row.high - row.low),
                }}
              />
              {benchmarks.map((b, i) => {
                const value = row.estimates.get(b.id);
                return value === undefined ? null : (
                  <Marker key={b.id} index={i} value={value} />
                );
              })}
            </span>
            <span className="br-gap">
              {row.gap === null ? "—" : points.format(row.gap * 100) + " pp"}
            </span>
          </button>
        ))}
      </div>
      <div className="br-inspector">
        <label>
          Selected prop{" "}
          <select
            value={selected.key}
            onChange={(e) => {
              setKey(e.target.value);
              buttons.current
                .get(e.target.value)
                ?.scrollIntoView({ block: "nearest" });
            }}
          >
            {rows.map((row) => (
              <option key={row.key} value={row.key}>
                {row.label}
              </option>
            ))}
          </select>
        </label>
        <div aria-live="polite">
          <h4>{selected.label}</h4>
          <p className="br-caption">
            {selected.estimates.size}/{benchmarks.length} estimates · Mean{" "}
            {meanPercent.format(selected.mean)}
            {selected.gap !== null && (
              <>
                {" "}
                · SD {points.format(Number((selected.sd * 100).toFixed(1)))} pp
                · Range {percent.format(selected.low)}–
                {percent.format(selected.high)}
              </>
            )}
          </p>
          <dl>
            {benchmarks.map((b, i) => {
              const value = selected.estimates.get(b.id);
              return (
                <div key={b.id}>
                  <dt>
                    <Marker index={i} />
                    {b.name}
                  </dt>
                  <dd>
                    {value === undefined
                      ? "No estimate"
                      : percent.format(value)}
                  </dd>
                </div>
              );
            })}
          </dl>
        </div>
      </div>
    </>
  );
}

export function ForecastRanges({
  cid,
  canManage,
  released,
}: {
  cid: number;
  canManage: boolean;
  released: Benchmark[];
}) {
  const [includeOpen, setIncludeOpen] = useState(false);
  const managing = canManage && includeOpen;
  const admin = useBenchmarks(cid, true, { enabled: managing });
  const data = managing ? admin.data : released;
  return (
    <section className="br-chart" aria-label="Forecast ranges">
      <div className="br-title">
        <h3>Forecast ranges</h3>
        {canManage && (
          <label>
            <input
              type="checkbox"
              checked={managing}
              onChange={(e) => setIncludeOpen(e.target.checked)}
            />{" "}
            Include unreleased estimates
          </label>
        )}
      </div>
      {managing && admin.error ? (
        <p role="alert">{admin.error.message}</p>
      ) : !data ? (
        <p>Loading estimates…</p>
      ) : (
        <RangeChart benchmarks={data} />
      )}
    </section>
  );
}
