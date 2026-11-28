import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/admin/users` (frontend.md §2.2, page 23; was `app/admin/users/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function AdminUsersPage() {
  return <PagePlaceholder name="Users" pattern="/admin/users" />;
}
