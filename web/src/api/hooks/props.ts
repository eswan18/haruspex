import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type {
  PropCreate,
  PropCreated,
  PropUpdate,
  PropWithOptions,
  VProp,
} from "../types.gen";
import { toArray, type OneOrMany, type QueryOptions } from "./options";

/** E14's filters. Several values for one filter are ORed; `null` means "no competition / no owner". */
export interface PropFilters {
  competition_id?: OneOrMany<number | null>;
  user_id?: OneOrMany<number | null>;
}

/**
 * E14 `GET /props` (`getProps`): by `prop_id` ascending. Filters are ANDed;
 * `competition_id=[3, null]` is "competition 3 or none".
 */
export function useProps(filters: PropFilters = {}, options: QueryOptions = {}) {
  const query = {
    competition_id: toArray(filters.competition_id),
    user_id: toArray(filters.user_id),
  };
  return useQuery({
    queryKey: keys.props.list(query),
    queryFn: ({ signal }) => api.get<VProp[]>("/props", { query, signal }),
    enabled: options.enabled ?? true,
  });
}

/**
 * E15 `GET /props/{id}` (`getPropById`): the prop with its options, or `null`
 * (a 200, not a 404) when it does not exist or cannot be seen.
 */
export function useProp(id: number | undefined, options: QueryOptions = {}) {
  return useQuery({
    queryKey: keys.props.detail(id ?? -1),
    queryFn: ({ signal }) =>
      api.get<PropWithOptions | null>(`/props/${id}`, { signal }),
    enabled: id !== undefined && (options.enabled ?? true),
  });
}

/** E16 `POST /props` (`createProp`). Field errors arrive in `ApiError.fields`. */
export const createProp = (input: PropCreate) =>
  api.post<PropCreated>("/props", input);
// Also E46's completeness and E24 (both under competitions), and E35.
export const createPropInvalidates = [
  keys.props.all,
  keys.competitions.all,
  keys.stats.all,
] as const;

/** E17 `PATCH /props/{id}` (`updateProp`). 204, even when nothing changed. */
export const updateProp = (input: { id: number; update: PropUpdate }) =>
  api.patch(`/props/${input.id}`, input.update);
export const updatePropInvalidates = [
  keys.props.all,
  keys.forecasts.all,
  keys.competitions.all,
  keys.stats.all,
] as const;

/** E18 `DELETE /props/{id}` (`deleteProp`). 204, even when nothing was deleted. */
export const deleteProp = (id: number) => api.delete(`/props/${id}`);
export const deletePropInvalidates = [
  keys.props.all,
  keys.forecasts.all,
  keys.competitions.all,
  keys.stats.all,
] as const;
