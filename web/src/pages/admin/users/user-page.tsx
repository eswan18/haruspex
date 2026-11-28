import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/admin/users/:userId` (frontend.md §2.2, page 24; was `app/admin/users/[userId]/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function AdminUserPage() {
  return <PagePlaceholder name="User" pattern="/admin/users/:userId" />;
}
