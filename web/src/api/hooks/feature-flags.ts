import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type { EnabledResponse } from "../types.gen";
import { useMe } from "./session";

/**
 * E40 `GET /me/feature-flags/{name}`: is this flag on for the reader?
 *
 * Same contract as the old `useFeatureFlag`: `enabled` is `false` while
 * loading, when signed out, and on ANY failure (the old route never returned
 * an error status; API.md §7 item 11). It does not ask at all until `/me`
 * says there is a user.
 */
export function useFeatureFlag(featureName: string) {
  const { user } = useMe();
  const query = useQuery({
    queryKey: keys.featureFlags.mine(featureName),
    queryFn: ({ signal }) =>
      api.get<EnabledResponse>(
        `/me/feature-flags/${encodeURIComponent(featureName)}`,
        { signal },
      ),
    enabled: Boolean(user),
    retry: false,
  });
  return {
    enabled: query.data?.enabled ?? false,
    // Not `isPending`: a query that is not enabled stays pending forever.
    isLoading: query.isLoading,
    error: query.error,
  };
}
