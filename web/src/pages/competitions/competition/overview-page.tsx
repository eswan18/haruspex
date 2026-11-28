import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions/:competitionId` (frontend.md §2.2, page 7; was `app/competitions/[competitionId]/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function CompetitionOverviewPage() {
  return <PagePlaceholder name="Competition overview" pattern="/competitions/:competitionId" />;
}
