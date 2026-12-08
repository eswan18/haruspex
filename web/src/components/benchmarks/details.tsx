import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { updateBenchmark } from "@/api/hooks/benchmarks";
import { keys } from "@/api/keys";
import type { Benchmark, BenchmarkUpdate } from "@/api/types.gen";
import { BenchmarkDescription } from "./description";

type Details = Pick<Benchmark, "name" | "description">;

export function BenchmarkDetailsFields({
  name,
  description,
  onNameChange,
  onDescriptionChange,
}: Details & {
  onNameChange: (value: string) => void;
  onDescriptionChange: (value: string) => void;
}) {
  return (
    <>
      <label>
        Benchmark name
        <input
          required
          value={name}
          onChange={(e) => onNameChange(e.target.value)}
        />
      </label>
      <label>
        Setup description (Markdown supported)
        <textarea
          rows={5}
          value={description}
          onChange={(e) => onDescriptionChange(e.target.value)}
        />
      </label>
    </>
  );
}

export function BenchmarkDetailsEditor({
  cid,
  benchmark,
}: {
  cid: number;
  benchmark: Benchmark;
}) {
  const cache = useQueryClient();
  const [edits, setEdits] = useState<BenchmarkUpdate | null>(null);
  const save = useMutation({
    mutationFn: (input: BenchmarkUpdate) =>
      updateBenchmark(cid, benchmark.id, input),
    onSuccess: async () => {
      await cache.invalidateQueries({
        queryKey: keys.competitions.detail(cid),
      });
      setEdits(null);
    },
  });
  if (!edits)
    return (
      <div className="benchmark-editor">
        <button
          type="button"
          onClick={() => {
            save.reset();
            setEdits({});
          }}
        >
          Edit benchmark details
        </button>
        {save.isSuccess && <p role="status">Benchmark details saved.</p>}
        <BenchmarkDescription text={benchmark.description} />
      </div>
    );
  const name = edits.name ?? benchmark.name;
  const description = edits.description ?? benchmark.description;
  const changes: BenchmarkUpdate = {};
  if (name.trim() !== benchmark.name) changes.name = name.trim();
  if (description !== benchmark.description) changes.description = description;
  return (
    <form
      className="benchmark-editor"
      onSubmit={(event) => {
        event.preventDefault();
        if (Object.keys(changes).length && name.trim()) save.mutate(changes);
      }}
    >
      <fieldset disabled={save.isPending}>
        <BenchmarkDetailsFields
          name={name}
          description={description}
          onNameChange={(name) => setEdits({ ...edits, name })}
          onDescriptionChange={(description) =>
            setEdits({ ...edits, description })
          }
        />
        <button
          className="submit"
          type="submit"
          disabled={!name.trim() || !Object.keys(changes).length}
        >
          Save details
        </button>
        <button type="button" onClick={() => setEdits(null)}>
          Cancel
        </button>
      </fieldset>
      {save.error && <p role="alert">{save.error.message}</p>}
    </form>
  );
}
