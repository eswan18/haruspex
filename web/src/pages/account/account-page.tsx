import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/account` (frontend.md §2.2, page 5; was `app/account/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function AccountPage() {
  return <PagePlaceholder name="Account" pattern="/account" />;
}
