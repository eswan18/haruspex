import {
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import { resetSession } from "../query-client";
import type { AppConfig, ImpersonationStart, Me, VUser } from "../types.gen";

/**
 * E51 `GET /me`: who the reader is. Never an error for a missing session;
 * anonymous is `{ user: null, impersonating: false }`.
 *
 * `user` is `undefined` while the first answer is on its way and `null` once
 * it is known that nobody is signed in, as the old `useCurrentUser` had it.
 */
export function useMe() {
  const query = useQuery({
    queryKey: keys.me,
    queryFn: ({ signal }) => api.get<Me>("/me", { signal }),
    // The session can end without the page hearing of it; the guard decides
    // from this, so it is worth re-asking more readily than the default.
    staleTime: 10_000,
  });
  const user: VUser | null | undefined = query.data?.user;
  return {
    me: query.data,
    user,
    impersonating: query.data?.impersonating ?? false,
    isLoading: query.isPending,
    error: query.error,
    refetch: query.refetch,
  };
}

/** E55 `GET /config`: the values the server used to render into pages. */
export function useConfig() {
  const query = useQuery({
    queryKey: keys.config,
    queryFn: ({ signal }) => api.get<AppConfig>("/config", { signal }),
    // Fixed for the life of a deployment.
    staleTime: Infinity,
  });
  return { config: query.data, isLoading: query.isPending, error: query.error };
}

/**
 * E54 `POST /logout`. Resolves once the cached session has been replaced, so
 * the caller can navigate straight after.
 */
export function useLogoutMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.post("/logout"),
    onSuccess: () => resetSession(queryClient),
  });
}

/**
 * E52 `POST /impersonation`: start viewing as another user. The caller
 * navigates to `/` afterwards (API.md E52).
 */
export function useStartImpersonation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: ImpersonationStart) => api.post("/impersonation", input),
    onSuccess: () => resetSession(queryClient),
  });
}

/**
 * E53 `DELETE /impersonation`: stop. The caller navigates to `/admin/users`
 * afterwards (API.md E53).
 */
export function useStopImpersonation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => api.delete("/impersonation"),
    onSuccess: () => resetSession(queryClient),
  });
}
