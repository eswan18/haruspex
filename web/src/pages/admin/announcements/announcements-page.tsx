import { PagePlaceholder } from "@/components/pages/page-placeholder";

/**
 * `/admin/announcements` (frontend.md §2.2, page 27; was `app/admin/announcements/page.tsx`).
 *
 * PLACEHOLDER: the scaffold declares the route and this file; the page's own
 * task replaces the body. The route, its guard and its loading state are in
 * `@/routes/route-table`.
 */
export default function AnnouncementsPage() {
  return <PagePlaceholder name="Send an announcement" pattern="/admin/announcements" />;
}
