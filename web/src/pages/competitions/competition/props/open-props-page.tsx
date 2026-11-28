import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions/:competitionId/props/open` (frontend.md §2.2, page 11; was `app/competitions/[competitionId]/props/open/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function OpenPropsPage() {
  return <PagePlaceholder name="Open props" pattern="/competitions/:competitionId/props/open" />;
}
