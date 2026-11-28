import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/props` (frontend.md §2.2, page 17; was `app/props/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function PersonalPropsPage() {
  return <PagePlaceholder name="Your props" pattern="/props" />;
}
