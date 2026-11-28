import { useMe } from "@/api/hooks/session";
import { ImpersonationIndicator } from "./impersonation-indicator";

/**
 * Was a server component asking `getImpersonatingAdmin()` and
 * `getUserFromCookies()`; both answers are now in `GET /me` (E51):
 * `impersonating`, and `user`, who is the person being viewed as.
 */
export function ImpersonationIndicatorWrapper() {
  const { user, impersonating } = useMe();

  if (!impersonating || !user) {
    return null;
  }

  return <ImpersonationIndicator impersonatedName={user.name || ""} />;
}
