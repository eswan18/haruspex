import { SuggestedPropsReview } from "./suggested-props-review";

/**
 * `/admin/suggested-props` (frontend.md §2.2, page 29; was
 * `app/admin/suggested-props/page.tsx`).
 *
 * The review queue reads its filter (`?reviewed=`) from the URL. The old
 * server page only wrapped the client component in `Suspense` for
 * `useSearchParams`; nothing needs that here. The queue loads its own data and
 * prints its own "Loading suggestions…" line, as it did.
 */
export default function SuggestedPropsPage() {
  return <SuggestedPropsReview />;
}
