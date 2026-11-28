import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { createElement, type ReactNode } from "react";
import { describe, expect, it } from "vitest";

import { competitionScore, userScoreBreakdown } from "@/mocks/builders";
import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { useCompetitionScores, useCompetitionScoresFor, useUserScoreBreakdown } from "./scores";
import { queryError, renderIdle, runQuery, serve } from "./test-utils";

describe("scores", () => {
  it("E46 GETs the scores with exclude_incomplete defaulting to false", async () => {
    const calls = serve("get", "/competitions/1/scores", competitionScore);
    const result = await runQuery(() => useCompetitionScores(1));
    expect(calls).toMatchObject([
      { method: "GET", path: "/competitions/1/scores", search: "?exclude_incomplete=false" },
    ]);
    expect(result.data?.incomplete_user_ids).toEqual([1]);
  });

  it("E46 passes exclude_incomplete=true", async () => {
    const calls = serve("get", "/competitions/1/scores", competitionScore);
    await runQuery(() => useCompetitionScores(1, { exclude_incomplete: true }));
    expect(calls[0]?.search).toBe("?exclude_incomplete=true");
  });

  it("E46 waits for an id", () => {
    expect(renderIdle(() => useCompetitionScores(undefined)).current.fetchStatus).toBe("idle");
  });

  it("E47 GETs one user's breakdown", async () => {
    const calls = serve("get", "/competitions/1/scores/users/2", userScoreBreakdown());
    const result = await runQuery(() => useUserScoreBreakdown(1, 2));
    expect(calls).toMatchObject([
      { method: "GET", path: "/competitions/1/scores/users/2", search: "" },
    ]);
    expect(result.data?.forecast_scores[0]?.prop_id).toBe(12);
  });

  it("E47 waits for both ids", () => {
    expect(renderIdle(() => useUserScoreBreakdown(1, undefined)).current.fetchStatus).toBe("idle");
    expect(renderIdle(() => useUserScoreBreakdown(undefined, 2)).current.fetchStatus).toBe("idle");
  });

  it("E47 surfaces the 404", async () => {
    server.use(
      failEndpoint(
        "get",
        "/competitions/1/scores/users/9",
        404,
        "NOT_FOUND",
        "User not found or has no scores for this competition",
      ),
    );
    const error = queryError(await runQuery(() => useUserScoreBreakdown(1, 9)));
    expect(error).toMatchObject({
      status: 404,
      code: "NOT_FOUND",
      message: "User not found or has no scores for this competition",
    });
  });

  it("E46 for several competitions: one request each, results in the order given, failures kept apart", async () => {
    const calls = serve("get", "/competitions/1/scores", competitionScore);
    server.use(
      failEndpoint("get", "/competitions/2/scores", 404, "NOT_FOUND", "Competition not found"),
    );
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const wrapper = ({ children }: { children: ReactNode }) =>
      createElement(QueryClientProvider, { client }, children);
    const { result } = renderHook(() => useCompetitionScoresFor([1, 2]), { wrapper });
    await waitFor(() => expect(result.current.every((r) => !r.isPending)).toBe(true));
    expect(calls).toMatchObject([{ path: "/competitions/1/scores", search: "?exclude_incomplete=false" }]);
    expect(result.current[0]?.data?.incomplete_user_ids).toEqual([1]);
    expect(queryError(result.current[1] as never).status).toBe(404);
  });
});
