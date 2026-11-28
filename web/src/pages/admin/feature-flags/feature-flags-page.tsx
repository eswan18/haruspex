import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/admin/feature-flags` (frontend.md §2.2, page 28; was `app/admin/feature-flags/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function FeatureFlagsPage() {
  return <PagePlaceholder name="Feature flags" pattern="/admin/feature-flags" />;
}
