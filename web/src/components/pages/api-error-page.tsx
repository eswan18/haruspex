import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Navigate, useLocation } from "react-router";

import { isApiError } from "@/api/errors";
import { keys } from "@/api/keys";
import ErrorPage from "@/components/pages/error-page";
import { StopSheet } from "@/components/stop-sheet/stop-sheet";
import { describeThrownError } from "@/lib/thrown-error";
import NotFound from "@/pages/not-found";
import { loginPath } from "@/routes/login-redirect";

export interface ApiErrorPageProps {
  /** What a query threw. Anything; an `ApiError` is read for its status. */
  error: unknown;
  /**
   * The old page's own wording for a refusal, where it had one (for example
   * "Private Competition" / "You are not a member of this competition.").
   * Without it a 403 prints the API's message as the title.
   */
  forbidden?: { title: string; message: string };
  /**
   * Print a 404 as an `Error` sheet titled with the API's message, as the
   * old pages did when they showed `result.error` (for example "Competition
   * not found"), instead of the generic "Page not found" sheet.
   */
  notFoundAsError?: boolean;
}

/**
 * The page to show when a page's data could not be loaded: the one mapping
 * from an API failure to a stop sheet (API.md §7 item 9).
 *
 *   401            → /login?redirect=<this page>   (the session is gone)
 *   403            → `Locked`  (InaccessiblePage's sheet)
 *   404            → `404`     (the not-found sheet)
 *   anything else  → `Error`   (ErrorPage, titled with the message)
 *
 * Usage, in a page: `if (query.error) return <ApiErrorPage error={query.error} />;`
 */
export function ApiErrorPage({
  error,
  forbidden,
  notFoundAsError = false,
}: ApiErrorPageProps) {
  const status = isApiError(error) ? error.status : undefined;
  const message = describeThrownError(error);

  if (status === 401) return <SessionEnded />;

  if (status === 403) {
    return (
      <StopSheet
        code="Locked"
        title={forbidden?.title ?? message}
        message={forbidden?.message}
      />
    );
  }

  if (status === 404 && !notFoundAsError) return <NotFound />;

  return <ErrorPage title={message} />;
}

/**
 * A page's query came back 401 although the shell believed there was a
 * session. Go to sign-in, and tell the shell so the navbar stops showing the
 * reader as signed in.
 */
function SessionEnded() {
  const location = useLocation();
  const queryClient = useQueryClient();
  useEffect(() => {
    void queryClient.invalidateQueries({ queryKey: keys.me });
  }, [queryClient]);
  return <Navigate to={loginPath(location)} replace />;
}
