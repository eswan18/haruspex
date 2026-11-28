import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/props/suggest` (frontend.md §2.2, page 19; was `app/props/suggest/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function SuggestPropPage() {
  return <PagePlaceholder name="Suggest a prop" pattern="/props/suggest" />;
}
