import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type {
  EnabledResponse,
  FeatureFlagCreate,
  FeatureFlagUpdate,
  IdResponse,
  VFeatureFlag,
} from "../types.gen";
import type { QueryOptions } from "./options";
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

/** E41 `GET /feature-flags` (`getFeatureFlags`): every flag row; site admins only. */
export function useFeatureFlags(options: QueryOptions = {}) {
  return useQuery({
    queryKey: keys.featureFlags.list(),
    queryFn: ({ signal }) =>
      api.get<VFeatureFlag[]>("/feature-flags", { signal }),
    enabled: options.enabled ?? true,
  });
}

/** E42 `POST /feature-flags` (`createFeatureFlag`). Returns the new id. */
export const createFeatureFlag = (input: FeatureFlagCreate) =>
  api.post<IdResponse>("/feature-flags", input);
// E41 and E40 (all under feature-flags).
export const createFeatureFlagInvalidates = [keys.featureFlags.all] as const;

/** E43 `PATCH /feature-flags/{id}` (`updateFeatureFlag`). 204. */
export const updateFeatureFlag = (input: {
  id: number;
  update: FeatureFlagUpdate;
}) => api.patch(`/feature-flags/${input.id}`, input.update);
export const updateFeatureFlagInvalidates = [keys.featureFlags.all] as const;
