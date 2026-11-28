import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions/:competitionId/props/awaiting` (frontend.md §2.2, page 12; was `app/competitions/[competitionId]/props/awaiting/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function AwaitingPropsPage() {
  return <PagePlaceholder name="Props awaiting result" pattern="/competitions/:competitionId/props/awaiting" />;
}
