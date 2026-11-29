import { Navigate, useParams } from "react-router";

import { useUser } from "@/api/hooks/users";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { loading } from "@/routes/loading";

import UserDetailCard from "./user-detail-card";

/**
 * `/admin/users/:userId` (frontend.md §2.2, page 24; was
 * `app/admin/users/[userId]/page.tsx`).
 *
 * The old page's two `redirect("/admin/users")` calls (an id that is not a
 * number, a user that does not exist) are client navigation to the same place.
 * The id is read with `parseInt`, as before, so `12abc` is user 12.
 */
export default function UserPage() {
  const { userId } = useParams();
  const id = parseInt(userId ?? "", 10);
  const user = useUser(Number.isNaN(id) ? undefined : id);

  if (Number.isNaN(id)) return <Navigate to="/admin/users" replace />;
  if (user.isPending) return loading.adminUsers;
  if (user.error) return <ApiErrorPage error={user.error} notFoundAsError />;
  if (!user.data) return <Navigate to="/admin/users" replace />;
  return <UserDetailCard user={user.data} />;
}
