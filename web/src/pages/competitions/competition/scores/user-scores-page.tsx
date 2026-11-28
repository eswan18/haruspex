import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions/:competitionId/scores/user/:userId` (frontend.md §2.2, page 16; was `app/competitions/[competitionId]/scores/user/[userId]/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function UserScoresPage() {
  return <PagePlaceholder name="Forecaster scores" pattern="/competitions/:competitionId/scores/user/:userId" />;
}
