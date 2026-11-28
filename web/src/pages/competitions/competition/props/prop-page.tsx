import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions/:competitionId/props/:propId` (frontend.md §2.2, page 15; was `app/competitions/[competitionId]/props/[propId]/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function CompetitionPropPage() {
  return <PagePlaceholder name="Prop" pattern="/competitions/:competitionId/props/:propId" />;
}
