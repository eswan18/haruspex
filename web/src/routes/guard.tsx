import type { ReactNode } from "react";
import { Navigate, useLocation } from "react-router";

import { useMe } from "@/api/hooks/session";
import { InaccessiblePage } from "@/components/inaccessible-page";
import { ApiErrorPage } from "@/components/pages/api-error-page";

import { loginPath } from "./login-redirect";
import type { RouteAccess } from "./route-table";

/**
 * What `proxy.ts` and `app/admin/layout.tsx` did for pages, in the browser.
 *
 * This decides only what to DRAW. The API is the authority: every endpoint
 * checks the session and the role itself, so a reader who gets past this by
 * editing the page still gets nothing from the server.
 *
 *   public     always renders.
 *   signed-in  while `/me` is loading: the route's loading sheet.
 *              no user: redirect to `/login?redirect=<path+query>`.
 *   admin      as signed-in, then: not a site admin → the old "No access"
 *              sheet (a refusal in place, not a redirect).
 *
 * While impersonating, `/me` returns the target with `is_admin: false`, so
 * an impersonating admin is refused the admin area exactly as before.
 */
export function Guard({
  access,
  loading = null,
  children,
}: {
  access: RouteAccess;
  /** Shown while the session is being read. */
  loading?: ReactNode;
  children: ReactNode;
}) {
  const { user, isLoading, error } = useMe();
  const location = useLocation();

  if (access === "public") return children;

  if (isLoading) return loading;

  // `/me` never fails for want of a session, so this is the network or the
  // server; sending the reader to sign in would not help them.
  if (user === undefined) return <ApiErrorPage error={error} />;

  if (user === null) return <Navigate to={loginPath(location)} replace />;

  if (access === "admin") {
    if (!user.is_admin) {
      return (
        <InaccessiblePage
          title="No access"
          message="Only admins can see this page."
        />
      );
    }
    // app/admin/layout.tsx's wrapper.
    return <div className="w-full">{children}</div>;
  }

  return children;
}
