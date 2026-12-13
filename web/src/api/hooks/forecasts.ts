import { useQueries, useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type {
  ChoiceForecastSave,
  ForecastCreate,
  ForecastUpdate,
  ForecastWithOptions,
  IdResponse,
  PropWithUserForecast,
  VForecast,
  VProp,
} from "../types.gen";
import { toArray, type OneOrMany, type QueryOptions } from "./options";

/** The sort keys E20 accepts (API.md §1.6). */
export type ForecastSortKey =
  | "forecast_id"
  | "forecast_created_at"
  | "forecast_updated_at"
  | "forecast"
  | "score"
  | "prop_id"
  | "user_id"
  | "user_name"
  | "competition_id"
  | "category_id"
  | "resolution_updated_at";

/**
 * E20's filters, ANDed. At least one of `user_id`, `competition_id` (`null`
 * counts) and `prop_id` must be given, or the server refuses the request: hold
 * the query back with `enabled` until there is one.
 */
export interface ForecastFilters {
  user_id?: number;
  /** A number, or `null` for "no competition"; absent for no filter. */
  competition_id?: number | null;
  prop_id?: number;
  /**
   * `resolution IN (the booleans) OR IS NULL (if null is given)`. Resolved
   * choice props and voids count as `null` here (API.md E20).
   */
  resolution?: OneOrMany<boolean | null>;
  sort?: ForecastSortKey;
  order?: "asc" | "desc";
}

/** E20 `GET /forecasts` (`getForecasts`). Order unspecified unless `sort` is given. */
export function useForecasts(
  filters: ForecastFilters,
  options: QueryOptions = {},
) {
  const query = { ...filters, resolution: toArray(filters.resolution) };
  return useQuery({
    queryKey: keys.forecasts.list(query),
    queryFn: ({ signal }) =>
      api.get<VForecast[]>("/forecasts", { query, signal }),
    enabled: options.enabled ?? true,
  });
}

/** E21 `POST /forecasts` (`createForecast`): a binary forecast, as the caller. */
export const createForecast = (input: ForecastCreate) =>
  api.post<IdResponse>("/forecasts", input);
// E20, E24 and E46 (under competitions), E25 and E15 (community average), E35.
export const createForecastInvalidates = [
  keys.forecasts.all,
  keys.props.all,
  keys.competitions.all,
  keys.stats.all,
] as const;

/** E22 `PATCH /forecasts/{id}` (`updateForecast`). The body is exactly `{ forecast }`. 204. */
export const updateForecast = (input: {
  id: number;
  update: ForecastUpdate;
}) => api.patch(`/forecasts/${input.id}`, input.update);
export const updateForecastInvalidates = [
  keys.forecasts.all,
  keys.props.all,
  keys.competitions.all,
] as const;

/** E23 `PUT /props/{id}/choice-forecast` (`saveChoiceForecast`): upsert a choice forecast. */
export const saveChoiceForecast = (input: {
  prop_id: number;
  save: ChoiceForecastSave;
}) =>
  api.put<IdResponse>(`/props/${input.prop_id}/choice-forecast`, input.save);
export const saveChoiceForecastInvalidates = [
  keys.forecasts.all,
  keys.props.all,
  keys.competitions.all,
  keys.stats.all,
] as const;

/** E24 `GET /competitions/{id}/unforecasted-props?user_id=` (`getUnforecastedProps`). */
export function useUnforecastedProps(
  competitionId: number | undefined,
  userId: number | undefined,
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.competitions.unforecastedProps(
      competitionId ?? -1,
      userId ?? -1,
    ),
    queryFn: ({ signal }) =>
      api.get<VProp[]>(`/competitions/${competitionId}/unforecasted-props`, {
        query: { user_id: userId },
        signal,
      }),
    enabled:
      competitionId !== undefined &&
      userId !== undefined &&
      (options.enabled ?? true),
  });
}

/**
 * E25 `GET /props/with-forecasts` (`getPropsWithUserForecasts`). A
 * `competitionId` of `null` means that user's personal props. `undefined`
 * (not yet known) holds the request back.
 */
export function usePropsWithUserForecasts(
  userId: number | undefined,
  competitionId: number | null | undefined,
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.props.withForecasts({
      user_id: userId ?? -1,
      competition_id: competitionId ?? null,
    }),
    queryFn: ({ signal }) =>
      api.get<PropWithUserForecast[]>("/props/with-forecasts", {
        query: { user_id: userId, competition_id: competitionId },
        signal,
      }),
    enabled:
      userId !== undefined &&
      competitionId !== undefined &&
      (options.enabled ?? true),
  });
}

/**
 * E25 for one reader in several competitions at once (the dashboard asks for
 * every live season, to count what the reader still owes). Same key and
 * request as `usePropsWithUserForecasts`, so the cache is shared with the
 * competition pages and a forecast save's invalidation refreshes these too.
 * One result per id, in the order given; a failure stays on its own result.
 */
export function usePropsWithUserForecastsFor(
  userId: number | undefined,
  competitionIds: readonly number[],
  options: QueryOptions = {},
) {
  return useQueries({
    queries: competitionIds.map((competitionId) => ({
      queryKey: keys.props.withForecasts({
        user_id: userId ?? -1,
        competition_id: competitionId,
      }),
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        api.get<PropWithUserForecast[]>("/props/with-forecasts", {
          query: { user_id: userId, competition_id: competitionId },
          signal,
        }),
      enabled: userId !== undefined && (options.enabled ?? true),
    })),
  });
}

/**
 * E26 `GET /forecasts/recently-resolved` (`getRecentlyResolvedForecasts`):
 * newest settled forecasts first. `limit` defaults to 3, as the server does.
 */
export function useRecentlyResolvedForecasts(
  userId: number | undefined,
  limit = 3,
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.forecasts.recentlyResolved({
      user_id: userId ?? -1,
      limit,
    }),
    queryFn: ({ signal }) =>
      api.get<ForecastWithOptions[]>("/forecasts/recently-resolved", {
        query: { user_id: userId, limit },
        signal,
      }),
    enabled: userId !== undefined && (options.enabled ?? true),
  });
}

/**
 * E24 and E20 for every one of several users in one competition: the inputs
 * of the admin forecast-progress board, which the old page fetched with one
 * action pair per user. `unforecasted[i]` and `forecasts[i]` belong to
 * `userIds[i]`. The keys and requests are those of `useUnforecastedProps` and
 * `useForecasts`, so a cached answer from either is shared. No retries: a
 * user whose read fails is shown as "no data" at once, as the old page did.
 */
export function useUserProgressQueries(
  competitionId: number | undefined,
  userIds: readonly number[],
) {
  const unforecasted = useQueries({
    queries: userIds.map((userId) => ({
      queryKey: keys.competitions.unforecastedProps(competitionId ?? -1, userId),
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        api.get<VProp[]>(`/competitions/${competitionId}/unforecasted-props`, {
          query: { user_id: userId },
          signal,
        }),
      enabled: competitionId !== undefined,
      retry: false,
    })),
  });
  const forecasts = useQueries({
    queries: userIds.map((userId) => {
      const query = {
        user_id: userId,
        competition_id: competitionId,
        resolution: toArray(undefined),
      };
      return {
        queryKey: keys.forecasts.list(query),
        queryFn: ({ signal }: { signal: AbortSignal }) =>
          api.get<VForecast[]>("/forecasts", { query, signal }),
        enabled: competitionId !== undefined,
        retry: false,
      };
    }),
  });
  return { unforecasted, forecasts };
}
