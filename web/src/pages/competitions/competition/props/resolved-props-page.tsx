import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions/:competitionId/props/resolved` (frontend.md §2.2, page 13; was `app/competitions/[competitionId]/props/resolved/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function ResolvedPropsPage() {
  return <PagePlaceholder name="Resolved props" pattern="/competitions/:competitionId/props/resolved" />;
}
