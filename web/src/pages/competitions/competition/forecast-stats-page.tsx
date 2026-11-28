import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/competitions/:competitionId/forecast-stats` (frontend.md §2.2, page 9; was `app/competitions/[competitionId]/forecast-stats/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function ForecastStatsPage() {
  return <PagePlaceholder name="Forecast stats" pattern="/competitions/:competitionId/forecast-stats" />;
}
