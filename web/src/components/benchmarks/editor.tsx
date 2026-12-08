import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";

import {
  createBenchmark,
  saveBenchmarkForecasts,
  useBenchmarks,
} from "@/api/hooks/benchmarks";
import { usePropsWithUserForecasts } from "@/api/hooks/forecasts";
import { keys } from "@/api/keys";
import type {
  Benchmark,
  BenchmarkPrediction,
  PropWithUserForecast,
} from "@/api/types.gen";

type Draft = { values: Record<number, string>; notes: string };
type Drafts = Record<number, Draft>;

// Key 0 is the yes/no probability. Real option IDs are positive.
function existingDraft(
  prop: PropWithUserForecast,
  benchmark?: Benchmark,
): Draft {
  const f = benchmark?.forecasts.find(
    (entry) => entry.prop_id === prop.prop_id,
  );
  const values: Record<number, string> = {};
  if (f?.forecast != null)
    values[0] = String(Number((f.forecast * 100).toPrecision(15)));
  for (const o of f?.options ?? [])
    values[o.option_id] = String(Number((o.probability * 100).toPrecision(15)));
  return { values, notes: f?.notes ?? "" };
}

function prediction(
  prop: PropWithUserForecast,
  draft: Draft,
): BenchmarkPrediction {
  function probability(key: number) {
    const raw = draft.values[key]?.trim();
    const n = Number(raw);
    if (!raw || !Number.isFinite(n) || n < 0 || n > 100)
      throw new Error(
        `Enter a percentage from 0 to 100 for prop ${prop.prop_id}.`,
      );
    return n / 100;
  }
  const row = { prop_id: prop.prop_id, notes: draft.notes };
  if (prop.prop_kind === "binary") return { ...row, forecast: probability(0) };
  const probabilities = prop.options.map((o) => ({
    option_id: o.option_id,
    probability: probability(o.option_id),
  }));
  if (
    prop.prop_kind === "one_of" &&
    Math.abs(probabilities.reduce((s, o) => s + o.probability, 0) - 1) > 1e-6
  )
    throw new Error(`Percentages for prop ${prop.prop_id} must total 100.`);
  return { ...row, probabilities };
}

function EntryForm({
  cid,
  props,
  benchmark,
  onCreated,
}: {
  cid: number;
  props: PropWithUserForecast[];
  benchmark?: Benchmark;
  onCreated: (id: number) => void;
}) {
  const cache = useQueryClient();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [drafts, setDrafts] = useState<Drafts>({});
  const [paste, setPaste] = useState("");
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const get = (p: PropWithUserForecast) =>
    drafts[p.prop_id] ?? existingDraft(p, benchmark);
  function update(p: PropWithUserForecast, draft: Draft) {
    setDrafts({ ...drafts, [p.prop_id]: draft });
    setMessage("");
  }
  function preview() {
    try {
      const next = { ...drafts };
      const seen = new Set<string>();
      const notesByProp = new Map<number, string>();
      const lines = paste.split(/\r?\n/).filter((line) => line.trim());
      for (const [i, line] of lines.entries()) {
        const [pid, oid, percent, note, ...extra] = line.split("\t");
        if (
          !percent?.trim() &&
          !note?.trim() &&
          !extra.length &&
          oid !== undefined
        )
          continue;
        const prop = props.find((p) => p.prop_id === Number(pid));
        const option = Number(oid);
        if (
          !prop ||
          (prop.prop_kind === "binary"
            ? option !== 0
            : !prop.options.some((o) => o.option_id === option)) ||
          !percent?.trim() ||
          !Number.isFinite(Number(percent)) ||
          Number(percent) < 0 ||
          Number(percent) > 100 ||
          extra.length
        )
          throw new Error(
            `Check the IDs, percentage, and columns on pasted line ${i + 1}.`,
          );
        const key = `${prop.prop_id}/${option}`;
        if (seen.has(key))
          throw new Error(`Repeated prediction on pasted line ${i + 1}.`);
        seen.add(key);
        if (note?.trim()) {
          const prior = notesByProp.get(prop.prop_id);
          if (prior !== undefined && prior !== note)
            throw new Error(
              `Supply one note for prop ${prop.prop_id}; pasted line ${i + 1} has a different note.`,
            );
          notesByProp.set(prop.prop_id, note);
        }
        const old = next[prop.prop_id] ?? existingDraft(prop, benchmark);
        next[prop.prop_id] = {
          values: { ...old.values, [option]: percent.trim() },
          notes: notesByProp.get(prop.prop_id) ?? old.notes,
        };
      }
      if (!seen.size)
        throw new Error("Enter at least one percentage before previewing.");
      setDrafts(next);
      setError("");
      setPaste("");
      setMessage(`Review ${seen.size} pasted values below, then save.`);
    } catch (e) {
      setError((e as Error).message);
    }
  }
  const save = useMutation({
    mutationFn: async () => {
      const entries = props
        .filter((p) => drafts[p.prop_id])
        .map((p) => prediction(p, drafts[p.prop_id]));
      if (benchmark) {
        await saveBenchmarkForecasts(cid, benchmark.id, entries);
        return benchmark.id;
      }
      return (
        await createBenchmark(cid, { name, description, forecasts: entries })
      ).id;
    },
    onSuccess: async (id) => {
      await cache.invalidateQueries({
        queryKey: keys.competitions.detail(cid),
      });
      setDrafts({});
      setError("");
      setMessage("Saved.");
      onCreated(id);
    },
  });
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        setError("");
        setMessage("");
        save.mutate();
      }}
    >
      <fieldset disabled={save.isPending}>
        {!benchmark && (
          <>
            <label>
              Benchmark name
              <input
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </label>
            <label>
              Setup description
              <textarea
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </label>
          </>
        )}
        {benchmark && <p>{benchmark.description}</p>}
        <details>
          <summary>Paste forecasts</summary>
          <label>
            Tab-separated columns: prop ID, option ID (0 for yes/no), percent,
            optional notes.
            <textarea
              rows={5}
              value={paste}
              onChange={(e) => setPaste(e.target.value)}
            />
          </label>
          <button
            type="button"
            onClick={() =>
              setPaste(
                props
                  .flatMap((p) =>
                    (p.prop_kind === "binary"
                      ? [0]
                      : p.options.map((o) => o.option_id)
                    ).map((o) => [p.prop_id, o, "", ""].join("\t")),
                  )
                  .join("\n"),
              )
            }
          >
            Load blank template
          </button>
          <button type="button" disabled={!paste.trim()} onClick={preview}>
            Preview in editor
          </button>
        </details>
        {props.map((p) => {
          const draft = get(p);
          const options =
            p.prop_kind === "binary"
              ? [{ option_id: 0, text: "Yes" }]
              : p.options;
          return (
            <fieldset className="bench-prop" key={p.prop_id}>
              <legend>
                #{p.prop_id} · {p.prop_text}
              </legend>
              {options.map((o) => (
                <label key={o.option_id}>
                  {o.text} (%){" "}
                  {o.option_id > 0 && <small>#{o.option_id}</small>}
                  <input
                    type="number"
                    step="any"
                    min="0"
                    max="100"
                    value={draft.values[o.option_id] ?? ""}
                    onChange={(e) =>
                      update(p, {
                        ...draft,
                        values: {
                          ...draft.values,
                          [o.option_id]: e.target.value,
                        },
                      })
                    }
                  />
                </label>
              ))}
              <label>
                Notes
                <textarea
                  value={draft.notes}
                  onChange={(e) =>
                    update(p, { ...draft, notes: e.target.value })
                  }
                />
              </label>
            </fieldset>
          );
        })}
        <button
          disabled={
            Boolean(paste.trim()) ||
            (Boolean(benchmark) && !Object.keys(drafts).length)
          }
        >
          {benchmark ? "Save changes" : "Create benchmark"}
        </button>
      </fieldset>
      {(error || save.error) && (
        <p role="alert">{error || save.error?.message}</p>
      )}
      {message && <p role="status">{message}</p>}
    </form>
  );
}

export function BenchmarkEditor({ cid, uid }: { cid: number; uid: number }) {
  const list = useBenchmarks(cid, true);
  const props = usePropsWithUserForecasts(uid, cid);
  const [selected, setSelected] = useState(0);
  if (list.error || props.error)
    return <p role="alert">{(list.error ?? props.error)?.message}</p>;
  if (!list.data || !props.data) return <p>Loading forecasts…</p>;
  return (
    <>
      <label>
        Benchmark
        <select
          value={selected}
          onChange={(e) => setSelected(Number(e.target.value))}
        >
          <option value={0}>New benchmark</option>
          {list.data.map((b) => (
            <option key={b.id} value={b.id}>
              {b.name}
            </option>
          ))}
        </select>
      </label>
      <EntryForm
        key={selected}
        cid={cid}
        props={props.data}
        benchmark={list.data.find((b) => b.id === selected)}
        onCreated={setSelected}
      />
    </>
  );
}
