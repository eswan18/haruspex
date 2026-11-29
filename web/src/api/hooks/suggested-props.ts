import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type {
  SuggestedPropCreate,
  SuggestedPropStatusUpdate,
  VSuggestedProp,
} from "../types.gen";
import type { QueryOptions } from "./options";

/** E36 `GET /suggested-props` (`getSuggestedProps`): site admins only; pending and decided together. */
export function useSuggestedProps(options: QueryOptions = {}) {
  return useQuery({
    queryKey: keys.suggestedProps.list(),
    queryFn: ({ signal }) =>
      api.get<VSuggestedProp[]>("/suggested-props", { signal }),
    enabled: options.enabled ?? true,
  });
}

/** E37 `GET /suggested-props/{id}` (`getSuggestedPropById`): site admins only; `null` when there is none. */
export function useSuggestedProp(
  id: number | undefined,
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.suggestedProps.detail(id ?? -1),
    queryFn: ({ signal }) =>
      api.get<VSuggestedProp | null>(`/suggested-props/${id}`, { signal }),
    enabled: id !== undefined && (options.enabled ?? true),
  });
}

/** E38 `POST /suggested-props` (`createSuggestedProp`). 204. */
export const createSuggestedProp = (input: SuggestedPropCreate) =>
  api.post("/suggested-props", input);
export const createSuggestedPropInvalidates = [
  keys.suggestedProps.all,
  keys.stats.all,
] as const;

/** E39 `PUT /suggested-props/{id}/status` (`setSuggestedPropStatus`): accept, reject or reopen (`null`). 204. */
export const setSuggestedPropStatus = (input: {
  id: number;
  update: SuggestedPropStatusUpdate;
}) => api.put(`/suggested-props/${input.id}/status`, input.update);
export const setSuggestedPropStatusInvalidates = [
  keys.suggestedProps.all,
  keys.stats.all,
] as const;
