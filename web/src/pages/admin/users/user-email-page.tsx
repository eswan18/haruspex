import { Navigate, useParams } from "react-router";

import { useUser } from "@/api/hooks/users";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { loading } from "@/routes/loading";

import SendEmailForm from "./send-email-form";

/**
 * `/admin/users/:userId/email` (frontend.md §2.2, page 25; was
 * `app/admin/users/[userId]/email/page.tsx`).
 *
 * As page 24, plus: an account with no address has nothing to write to, so
 * the reader is sent to that account's page instead of a form.
 */
export default function UserEmailPage() {
  const { userId } = useParams();
  const id = parseInt(userId ?? "", 10);
  const user = useUser(Number.isNaN(id) ? undefined : id);

  if (Number.isNaN(id)) return <Navigate to="/admin/users" replace />;
  if (user.isPending) return loading.adminUsers;
  if (user.error) return <ApiErrorPage error={user.error} notFoundAsError />;
  if (!user.data) return <Navigate to="/admin/users" replace />;
  // Nothing to write to, so there is no form to show.
  if (!user.data.email) return <Navigate to={`/admin/users/${id}`} replace />;
  return <SendEmailForm user={user.data} />;
}
