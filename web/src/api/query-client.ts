import { QueryClient } from "@tanstack/react-query";

import { isApiError } from "./errors";
import { keys } from "./keys";

/**
 * The app's query client.
 *
 * - No retry on a 4xx: the API has refused, and asking again changes nothing.
 *   A 5xx or a network failure is retried once.
 * - Mutations are never retried: a write that may have landed must not be
 *   sent twice.
 * - `staleTime` 30 s: a page and the navbar asking for the same list within a
 *   navigation share one request, but nothing stays stale for long. The old
 *   app refetched on every navigation; mutations invalidate explicitly.
 * - No refetch on window focus: the old app did not, and a form that
 *   re-renders under the reader while they are in another tab is a surprise.
 */
export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: (failureCount, error) => {
          if (isApiError(error) && error.status >= 400 && error.status < 500) {
            return false;
          }
          return failureCount < 1;
        },
        staleTime: 30_000,
        refetchOnWindowFocus: false,
      },
      mutations: {
        retry: false,
      },
    },
  });
}

/**
 * After anything that changes who the reader is (sign-out, starting or
 * stopping impersonation): everything cached was fetched as someone else.
 *
 * `me` is refetched first and in place, so the shell does not flash its
 * loading state; every other query is then reset, which refetches the ones on
 * screen and drops the rest.
 */
export async function resetSession(queryClient: QueryClient): Promise<void> {
  await queryClient.cancelQueries();
  await queryClient.refetchQueries({ queryKey: keys.me });
  await queryClient.resetQueries({
    predicate: (query) => query.queryKey[0] !== keys.me[0],
  });
}
