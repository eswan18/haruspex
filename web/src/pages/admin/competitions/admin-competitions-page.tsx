import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/admin/competitions` (frontend.md §2.2, page 26; was `app/admin/competitions/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function AdminCompetitionsPage() {
  return <PagePlaceholder name="Competitions (admin)" pattern="/admin/competitions" />;
}
