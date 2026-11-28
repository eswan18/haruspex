import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type { CompetitionWithRole } from "../types.gen";

/**
 * E1 `GET /competitions`: every competition the reader can see, by name
 * descending. The API does NOT hide upcoming competitions; hiding them from
 * non-admins is a display rule the caller applies (API.md §7 item 2).
 *
 * Defined by the scaffold because the navbar's Competitions menu needs it;
 * the competitions task owns the rest of this file.
 */
export function useCompetitions(options: { enabled?: boolean } = {}) {
  return useQuery({
    queryKey: keys.competitions.list(),
    queryFn: ({ signal }) =>
      api.get<CompetitionWithRole[]>("/competitions", { signal }),
    enabled: options.enabled ?? true,
  });
}
