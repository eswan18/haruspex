import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/admin/forecast-progress` (frontend.md §2.2, page 31; was `app/admin/forecast-progress/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function ForecastProgressPage() {
  return <PagePlaceholder name="Forecast progress" pattern="/admin/forecast-progress" />;
}
