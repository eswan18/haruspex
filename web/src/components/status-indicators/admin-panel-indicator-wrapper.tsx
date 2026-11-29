import { useMe } from "@/api/hooks/session";
import { AdminPanelIndicator } from "./admin-panel-indicator";

/** Was a server component; the role now comes from `GET /me`. */
export function AdminPanelIndicatorWrapper() {
  const { user } = useMe();

  if (!user?.is_admin) {
    return null;
  }

  return <AdminPanelIndicator />;
}
