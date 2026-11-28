import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions/:competitionId/members` (frontend.md §2.2, page 10; was `app/competitions/[competitionId]/members/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function MembersPage() {
  return <PagePlaceholder name="Members" pattern="/competitions/:competitionId/members" />;
}
