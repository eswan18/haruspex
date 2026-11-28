import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions` (frontend.md §2.2, page 6; was `app/competitions/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function CompetitionsPage() {
  return <PagePlaceholder name="Competitions" pattern="/competitions" />;
}
