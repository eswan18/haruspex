import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/admin` (frontend.md §2.2, page 22; was `app/admin/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function AdminIndexPage() {
  return <PagePlaceholder name="Admin" pattern="/admin" />;
}
