import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/admin/users/:userId/email` (frontend.md §2.2, page 25; was `app/admin/users/[userId]/email/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function AdminUserEmailPage() {
  return <PagePlaceholder name="Email a user" pattern="/admin/users/:userId/email" />;
}
