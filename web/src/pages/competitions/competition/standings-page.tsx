import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions/:competitionId/standings` (frontend.md §2.2, page 8; was `app/competitions/[competitionId]/standings/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function StandingsPage() {
  return <PagePlaceholder name="Standings" pattern="/competitions/:competitionId/standings" />;
}
