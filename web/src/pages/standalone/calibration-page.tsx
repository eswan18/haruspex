import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/standalone/calibration` (frontend.md §2.2, page 21; was `app/standalone/calibration/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function CalibrationPage() {
  return <PagePlaceholder name="Calibration" pattern="/standalone/calibration" />;
}
