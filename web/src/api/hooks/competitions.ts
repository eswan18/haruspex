import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type {
  Competition,
  CompetitionCreate,
  CompetitionUpdate,
  CompetitionWithRole,
} from "../types.gen";
import type { QueryOptions } from "./options";

/*
 * Competitions (API.md §4.1). Reads are hooks; writes are plain async
 * functions for `useServerAction`, each with the keys it invalidates. A
 * write takes ONE argument (that is what `useServerAction` passes), so an
 * endpoint with a path id and a body takes `{ id, update }`.
 */

/**
 * E1 `GET /competitions` (`getCompetitions`): every competition the reader can
 * see, by name descending. The API does NOT hide upcoming competitions;
 * hiding them from non-admins is a display rule the caller applies (API.md
 * §7 item 2).
 */
export function useCompetitions(options: QueryOptions = {}) {
  return useQuery({
    queryKey: keys.competitions.list(),
    queryFn: ({ signal }) =>
      api.get<CompetitionWithRole[]>("/competitions", { signal }),
    enabled: options.enabled ?? true,
  });
}

/** E2 `GET /competitions/writable` (`getWritableCompetitions`): where the reader may add props. */
export function useWritableCompetitions(options: QueryOptions = {}) {
  return useQuery({
    queryKey: keys.competitions.writable(),
    queryFn: ({ signal }) =>
      api.get<Competition[]>("/competitions/writable", { signal }),
    enabled: options.enabled ?? true,
  });
}

/**
 * E3 `GET /competitions/{id}` (`getCompetitionById`). 404 when absent or
 * hidden. Held back until `id` is known.
 */
export function useCompetition(
  id: number | undefined,
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.competitions.detail(id ?? -1),
    queryFn: ({ signal }) =>
      api.get<Competition>(`/competitions/${id}`, { signal }),
    enabled: id !== undefined && (options.enabled ?? true),
  });
}

/** E4 `POST /competitions` (`createCompetition`). 204. Send a private competition's dates as explicit `null`. */
export const createCompetition = (input: CompetitionCreate) =>
  api.post("/competitions", input);
export const createCompetitionInvalidates = [
  keys.competitions.all,
  keys.stats.all,
] as const;

/** E5 `PATCH /competitions/{id}` (`updateCompetition`). 204. */
export const updateCompetition = (input: {
  id: number;
  update: CompetitionUpdate;
}) => api.patch(`/competitions/${input.id}`, input.update);
// Dates change every prop's effective deadline, so props and forecasts too.
export const updateCompetitionInvalidates = [
  keys.competitions.all,
  keys.props.all,
  keys.forecasts.all,
  keys.stats.all,
] as const;

/** E6 `DELETE /competitions/{id}` (`deleteCompetition`). 204. */
export const deleteCompetition = (id: number) =>
  api.delete(`/competitions/${id}`);
export const deleteCompetitionInvalidates = [
  keys.competitions.all,
  keys.props.all,
  keys.stats.all,
] as const;
