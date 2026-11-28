import { useQueries, useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type { CompetitionScore, UserScoreBreakdown } from "../types.gen";
import type { QueryOptions } from "./options";

/**
 * E46 `GET /competitions/{id}/scores` (`getCompetitionScores`): unsorted;
 * ranking is the frontend's. `exclude_incomplete` defaults to `false`.
 */
export function useCompetitionScores(
  competitionId: number | undefined,
  filters: { exclude_incomplete?: boolean } = {},
  options: QueryOptions = {},
) {
  const exclude = filters.exclude_incomplete ?? false;
  return useQuery({
    queryKey: keys.competitions.scores(competitionId ?? -1, {
      exclude_incomplete: exclude,
    }),
    queryFn: ({ signal }) =>
      api.get<CompetitionScore>(`/competitions/${competitionId}/scores`, {
        query: { exclude_incomplete: exclude },
        signal,
      }),
    enabled: competitionId !== undefined && (options.enabled ?? true),
  });
}

/**
 * E46 for several competitions at once (the dashboard asks for every season
 * it lists). Same key and request as `useCompetitionScores`, so the cache is
 * shared; one result per id, in the order given. A failure stays on its own
 * result, so a caller can drop that season and keep the rest.
 */
export function useCompetitionScoresFor(
  competitionIds: readonly number[],
  options: QueryOptions = {},
) {
  return useQueries({
    queries: competitionIds.map((id) => ({
      queryKey: keys.competitions.scores(id, { exclude_incomplete: false }),
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        api.get<CompetitionScore>(`/competitions/${id}/scores`, {
          query: { exclude_incomplete: false },
          signal,
        }),
      enabled: options.enabled ?? true,
    })),
  });
}

/** E47 `GET /competitions/{id}/scores/users/{user_id}` (`getUserScoreBreakdown`). 404 when the user has no scores. */
export function useUserScoreBreakdown(
  competitionId: number | undefined,
  userId: number | undefined,
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.competitions.scoreBreakdown(
      competitionId ?? -1,
      userId ?? -1,
    ),
    queryFn: ({ signal }) =>
      api.get<UserScoreBreakdown>(
        `/competitions/${competitionId}/scores/users/${userId}`,
        { signal },
      ),
    enabled:
      competitionId !== undefined &&
      userId !== undefined &&
      (options.enabled ?? true),
  });
}
