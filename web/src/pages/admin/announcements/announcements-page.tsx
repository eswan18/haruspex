import AnnouncementForm from "./announcement-form";

/**
 * `/admin/announcements` (frontend.md §2.2, page 27; was
 * `app/admin/announcements/page.tsx`).
 *
 * One message to everyone. The admin guard keeps non-admins off the page, and
 * the API behind the form checks again. The page reads nothing itself: the
 * form counts its own audience when asked to send.
 */
export default function AnnouncementsPage() {
  return <AnnouncementForm />;
}
