import { useMe } from "@/api/hooks/session";
import { useUsers } from "@/api/hooks/users";
import { ApiErrorPage } from "@/components/pages/api-error-page";
import { loading } from "@/routes/loading";

import UsersTable from "./users-table";

/**
 * `/admin/users` (frontend.md §2.2, page 23; was `app/admin/users/page.tsx`).
 *
 * Every account, from E31. The old page sent an unauthorised failure to
 * `/login` and threw anything else at the error boundary; `ApiErrorPage`
 * does the same (401 to sign-in, otherwise an error sheet). The viewer's own
 * id only marks their row.
 */
export default function UsersPage() {
  const users = useUsers();
  const { user: viewer } = useMe();
  if (users.isPending) return loading.adminUsers;
  if (users.error) return <ApiErrorPage error={users.error} notFoundAsError />;
  return <UsersTable data={users.data} currentUserId={viewer?.id ?? null} />;
}
