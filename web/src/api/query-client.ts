import { notifyManager, QueryClient } from "@tanstack/react-query";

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
 * loading state. Every other query is then dropped, and nothing else is
 * fetched here: which queries the new reader should send is decided by the
 * next render, which is the first to see the new `me` (a query enabled only
 * for a signed-in reader turns off, the guard replaces a signed-in page with a
 * redirect, the caller navigates). Each dropped query is
 *
 * - reset, so a component showing it hears that its data is gone and
 *   re-renders: nothing of the previous reader stays on screen; and
 * - removed from the cache, so on that render its observer attaches to a
 *   fresh query, which it fetches only if its `enabled` holds for the new
 *   reader.
 *
 * (A query cancelled mid-way through its first fetch has no data to drop, so
 * its component is not told to re-render; it fetches on its next render. Every
 * caller navigates straight after, which re-renders the page.)
 *
 * Refetching on the spot (`resetQueries`) is what this replaced: it fetched
 * every query on screen with the options of the render before, as the old
 * reader saw them, so signing out asked for the navbar's feature flag and a
 * signed-in page's own data with no session, and the server refused them
 * (smoke finding F2, docs/rewrite/notes/smoke.md).
 */
export async function resetSession(queryClient: QueryClient): Promise<void> {
  await queryClient.cancelQueries();
  await queryClient.refetchQueries({ queryKey: keys.me });
  const queryCache = queryClient.getQueryCache();
  notifyManager.batch(() => {
    for (const query of queryCache.findAll()) {
      if (query.queryKey[0] === keys.me[0]) continue;
      query.reset();
      queryCache.remove(query);
    }
  });
}
