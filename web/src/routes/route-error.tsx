import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useLocation, useNavigate, useRouteError } from "react-router";

import { StopSheet } from "@/components/stop-sheet/stop-sheet";
import { captureException } from "@/lib/monitoring";

/**
 * The route-level boundary (was `app/error.tsx`): anything a page throws
 * while rendering lands here, inside the shell, so the navbar survives and
 * the reader is offered the one thing that often works.
 *
 * "Try again" was Next's `reset`. Here it drops the failed queries and
 * navigates to the same URL, which clears the router's error and renders the
 * page afresh. There is no `digest` in a client-only app, so the old
 * "Reference <digest>" line is gone.
 */
export function RouteError() {
  const error = useRouteError();
  const navigate = useNavigate();
  const location = useLocation();
  const queryClient = useQueryClient();

  useEffect(() => {
    captureException(error);
  }, [error]);

  const reset = () => {
    void queryClient.resetQueries({
      predicate: (query) => query.state.status === "error",
    });
    void navigate(location.pathname + location.search + location.hash, {
      replace: true,
    });
  };

  return (
    <StopSheet
      code="Error"
      title="Something went wrong"
      message="This page didn't load. The failure has been reported."
      actions={[
        { label: "Try again", onClick: reset, primary: true },
        { label: "Return home", href: "/" },
      ]}
    />
  );
}
