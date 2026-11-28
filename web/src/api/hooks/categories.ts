import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type { Category } from "../types.gen";
import type { QueryOptions } from "./options";

/** E30 `GET /categories` (`getCategories`): order unspecified; sort for display. Signed in only. */
export function useCategories(options: QueryOptions = {}) {
  return useQuery({
    queryKey: keys.categories.list(),
    queryFn: ({ signal }) => api.get<Category[]>("/categories", { signal }),
    enabled: options.enabled ?? true,
  });
}
