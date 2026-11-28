import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/props/:propId` (frontend.md §2.2, page 20; was `app/props/[propId]/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function PropPage() {
  return <PagePlaceholder name="Prop" pattern="/props/:propId" />;
}
