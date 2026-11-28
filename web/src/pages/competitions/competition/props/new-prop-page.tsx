import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions/:competitionId/props/new` (frontend.md §2.2, page 14; was `app/competitions/[competitionId]/props/new/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function NewCompetitionPropPage() {
  return <PagePlaceholder name="New prop" pattern="/competitions/:competitionId/props/new" />;
}
