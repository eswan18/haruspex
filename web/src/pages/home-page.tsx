import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/` (frontend.md §2.2, page 1; was `app/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function HomePage() {
  return <PagePlaceholder name="Home" pattern="/" />;
}
