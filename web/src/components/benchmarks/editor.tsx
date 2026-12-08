import { useEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";

import {
  createBenchmark,
  saveBenchmarkForecasts,
} from "@/api/hooks/benchmarks";
import { parseBenchmarkPaste } from "./parse-paste";
import { useRouter } from "@/lib/navigation";
import "./benchmarks.css";
import { keys } from "@/api/keys";
import type {
  Benchmark,
  BenchmarkPrediction,
  PropWithUserForecast,
} from "@/api/types.gen";

type Draft = { values: Record<number, string>; notes: string };
type Drafts = Record<number, Draft>;
type PasteFeedback = {
  issues: string[];
  missing: number[];
  count: number;
  reminders: string[];
};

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

export function BenchmarkEditor({
  cid,
  props,
  benchmark,
}: {
  cid: number;
  props: PropWithUserForecast[];
  benchmark?: Benchmark;
}) {
  const cache = useQueryClient();
  const router = useRouter();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [drafts, setDrafts] = useState<Drafts>({});
  const [paste, setPaste] = useState("");
  const [feedback, setFeedback] = useState<PasteFeedback>();
  const [message, setMessage] = useState("");
  const parseResult = useRef<HTMLElement>(null);
  useEffect(() => {
    if (feedback) parseResult.current?.focus();
  }, [feedback]);
  const get = (p: PropWithUserForecast) =>
    drafts[p.prop_id] ?? existingDraft(p, benchmark);
  function update(p: PropWithUserForecast, draft: Draft) {
    setDrafts({ ...drafts, [p.prop_id]: draft });
    setMessage("");
    if (!paste.trim()) setFeedback(undefined);
  }
  function changePaste(text: string) {
    setPaste(text);
    setMessage("");
    setFeedback(undefined);
  }
  function parsePaste() {
    const { entries, issues, missing, count } = parseBenchmarkPaste(
      paste,
      props,
    );
    const reminders: string[] = [];
    if (!issues.length) {
      const next = { ...drafts };
      for (const prop of props) {
        const entry = entries.get(prop.prop_id);
        if (!entry) continue;
        const previous = get(prop);
        const draft = {
          values: { ...previous.values, ...entry.values },
          notes: entry.notes ?? previous.notes,
        };
        next[prop.prop_id] = draft;
        const missingOptions = prop.options.filter(
          (o) => !draft.values[o.option_id]?.trim(),
        );
        if (missingOptions.length) {
          reminders.push(
            `Prop #${prop.prop_id} still needs percentages for options ${missingOptions.map((o) => o.option_id).join(", ")}.`,
          );
        } else {
          try {
            prediction(prop, draft);
          } catch (e) {
            reminders.push((e as Error).message);
          }
        }
      }
      setDrafts(next);
      setPaste("");
    }
    setMessage("");
    setFeedback({ issues, missing, count, reminders });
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
      setFeedback(undefined);
      setMessage("Saved.");
      if (!benchmark)
        router.replace(`/competitions/${cid}/benchmarks/${id}/edit`);
    },
  });
  return (
    <form
      className="benchmark-editor"
      onSubmit={(event) => {
        event.preventDefault();
        if (paste.trim()) return;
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
              Setup description (Markdown supported)
              <textarea
                rows={5}
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </label>
          </>
        )}
        <details>
          <summary>Paste forecasts</summary>
          <label>
            Tab-separated columns: prop ID, option ID (0 for yes/no), percent,
            optional notes.
            <textarea
              rows={5}
              value={paste}
              aria-invalid={Boolean(feedback?.issues.length)}
              aria-describedby={feedback ? "paste-feedback" : undefined}
              onChange={(e) => changePaste(e.target.value)}
            />
          </label>
          <button
            type="button"
            onClick={() =>
              changePaste(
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
          <button type="button" disabled={!paste.trim()} onClick={parsePaste}>
            Parse forecasts
          </button>
          {paste.trim() && !feedback && (
            <p role="status">Parse the pasted text before saving.</p>
          )}
          {feedback && (
            <div
              id="paste-feedback"
              className="bench-paste-feedback"
              role={feedback.issues.length ? "alert" : "status"}
            >
              {feedback.issues.length > 0 ? (
                <>
                  <strong tabIndex={-1} ref={parseResult}>
                    Parsing failed. Correct the errors and parse again.
                  </strong>
                  <ul>
                    {feedback.issues.map((issue) => (
                      <li key={issue}>{issue}</li>
                    ))}
                  </ul>
                </>
              ) : (
                <>
                  <strong tabIndex={-1} ref={parseResult}>
                    Parsed {feedback.count}{" "}
                    {feedback.count === 1 ? "value" : "values"} into the editor.
                    Review below, then save.
                  </strong>
                  {feedback.reminders.length > 0 && (
                    <ul>
                      {feedback.reminders.map((note) => (
                        <li key={note}>{note}</li>
                      ))}
                    </ul>
                  )}
                </>
              )}
              {feedback.missing.length > 0 && (
                <details>
                  <summary>
                    Props without a valid value in this paste (
                    {feedback.missing.length})
                  </summary>
                  <p>
                    {feedback.missing.map((id) => `#${id}`).join(", ")}. You can
                    submit a partial batch.
                  </p>
                </details>
              )}
            </div>
          )}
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
          type="submit"
          className="submit"
          disabled={
            Boolean(paste.trim()) ||
            (Boolean(benchmark) && !Object.keys(drafts).length)
          }
        >
          {benchmark ? "Save changes" : "Create benchmark"}
        </button>
      </fieldset>
      {save.error && <p role="alert">{save.error.message}</p>}
      {message && <p role="status">{message}</p>}
    </form>
  );
}
