import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/unsubscribe` (frontend.md §2.2, page 4; was `app/unsubscribe/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function UnsubscribePage() {
  return <PagePlaceholder name="Unsubscribe" pattern="/unsubscribe" />;
}
