import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/props/new` (frontend.md §2.2, page 18; was `app/props/new/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function NewPersonalPropPage() {
  return <PagePlaceholder name="New personal prop" pattern="/props/new" />;
}
