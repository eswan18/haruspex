import { http, HttpResponse } from "msw";
import type { Benchmark } from "../api/types.gen";
import { apiPath, noContent } from "./http";

export const sampleBenchmark: Benchmark = {
  id: 1,
  name: "E2E baseline",
  description: "",
  score: 0.25,
  scored: 2,
  forecasts: [
    {
      prop_id: 1,
      prop_text: "Binary prop",
      forecast: 0.5,
      notes: "",
      options: [],
      score: 0.25,
    },
    {
      prop_id: 2,
      prop_text: "Choice prop",
      forecast: null,
      notes: "",
      score: 0.25,
      options: [
        { option_id: 3, text: "North", probability: 0.5 },
        { option_id: 4, text: "South", probability: 0.5 },
      ],
    },
  ],
};

export function benchmarksHandlers(benchmarks: Benchmark[] = []) {
  return [
    http.get(apiPath("/competitions/:id/benchmarks"), () =>
      HttpResponse.json(benchmarks),
    ),
    http.post(apiPath("/competitions/:id/benchmarks"), () =>
      HttpResponse.json({ id: 1 }),
    ),
    http.patch(apiPath("/competitions/:id/benchmarks/:benchmark"), () => noContent()),
    http.put(apiPath("/competitions/:id/benchmarks/:benchmark/forecasts"), () =>
      noContent(),
    ),
  ];
}
