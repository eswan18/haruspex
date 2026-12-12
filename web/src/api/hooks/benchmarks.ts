import { useQuery } from "@tanstack/react-query";
import type { QueryOptions } from "./options";
import { api } from "../client";
import { keys } from "../keys";
import type {
  Benchmark,
  BenchmarkCreate,
  BenchmarkUpdate,
  BenchmarkPrediction,
  IdResponse,
} from "../types.gen";

const path = (id: number) => `/competitions/${id}/benchmarks`;

/** A competition's benchmarks; `undefined` (not yet known) holds the request back. */
export function useBenchmarks(
  id: number | undefined,
  manage = false,
  options: QueryOptions = {},
) {
  return useQuery({
    enabled: id !== undefined && (options.enabled ?? true),
    queryKey: keys.competitions.benchmarks(id ?? -1, manage),
    queryFn: ({ signal }) =>
      api.get<Benchmark[]>(path(id!), { signal, query: { manage } }),
  });
}

export function createBenchmark(id: number, input: BenchmarkCreate) {
  return api.post<IdResponse>(path(id), input);
}
export function updateBenchmark(cid: number, id: number, input: BenchmarkUpdate) {
  return api.patch(`${path(cid)}/${id}`, input);
}

export function saveBenchmarkForecasts(
  id: number,
  benchmark: number,
  forecasts: BenchmarkPrediction[],
) {
  return api.put(`${path(id)}/${benchmark}/forecasts`, { forecasts });
}
