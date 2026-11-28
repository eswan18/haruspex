import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/admin/stats` (frontend.md §2.2, page 30; was `app/admin/stats/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function AdminStatsPage() {
  return <PagePlaceholder name="Stats" pattern="/admin/stats" />;
}
