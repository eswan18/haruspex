import { LoadingSheet } from "@/components/stop-sheet/loading-sheet";
import { PageLoading } from "@/components/ui/page-loading";

/**
 * The old `loading.tsx` files, one entry each (frontend.md §2.0, "Loading
 * files"): same component, same row count, same screen-reader label.
 *
 * Next showed these while the server page streamed. Here each is shown
 * (a) by the guard while `/me` is being read, (b) while the page's code
 * chunk loads, and (c) by the page itself while its queries are pending:
 *
 *   if (query.isPending) return loading.account;
 *
 * Routes that had no loading file (`/`, `/help`, `/unsubscribe`, `/admin`,
 * `/admin/announcements`, `/admin/stats`) have no entry and show nothing.
 */
export const loading = {
  /** app/account/loading.tsx */
  account: <LoadingSheet rows={3} label="Loading your account" />,
  /** app/competitions/loading.tsx: `/competitions` only; the subtree overrides it. */
  competitions: <PageLoading text="Loading competition..." />,
  /** app/competitions/[competitionId]/loading.tsx: every page under a competition. */
  competition: <LoadingSheet rows={5} label="Loading competition" />,
  /** app/props/loading.tsx: `/props`, `/props/new`, `/props/suggest`, `/props/[propId]`. */
  props: <LoadingSheet rows={5} label="Loading your props" />,
  /** The inline Suspense fallback in app/props/[propId]/page.tsx: that page's own data. */
  prop: <LoadingSheet rows={4} label="Loading prop" />,
  /** app/standalone/calibration/loading.tsx */
  calibration: <LoadingSheet rows={4} label="Loading your calibration" />,
  /** app/admin/users/loading.tsx: `/admin/users/**`. */
  adminUsers: <LoadingSheet rows={6} label="Loading users" />,
  /** app/admin/competitions/loading.tsx */
  adminCompetitions: <LoadingSheet rows={5} label="Loading competitions" />,
  /** app/admin/feature-flags/loading.tsx */
  adminFeatureFlags: <LoadingSheet rows={3} label="Loading feature flags" />,
  /** app/admin/suggested-props/loading.tsx */
  adminSuggestedProps: <LoadingSheet rows={4} label="Loading suggestions" />,
  /** app/admin/forecast-progress/loading.tsx */
  adminForecastProgress: (
    <LoadingSheet rows={6} label="Loading forecast progress" />
  ),
} as const;
