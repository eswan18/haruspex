import { useNavigate } from "react-router";

import { useLogoutMutation } from "@/api/hooks/session";
import { useToast } from "@/hooks/use-toast";
import { describeThrownError } from "@/lib/thrown-error";

/**
 * Sign out, then optionally go somewhere. Same call as the old hook:
 * `const logout = useLogout("/login")`.
 *
 * As before: `POST /logout`, a console line, `/me` re-read, then the
 * navigation, and no toast. Unlike before, sign-out expires every session
 * cookie, not only `token` (DECISIONS.md, 36).
 *
 * A failed request leaves the reader where they are, still signed in, and
 * says so: "Failed to sign out" over the reason (the API client's message,
 * or "Please try again." when there is none). Only logging it let the reader
 * walk away believing they had signed out while the cookies were still there.
 *
 * The navigation is committed synchronously (`flushSync`): when the mutation
 * resolves, the new `/me` is in the cache but no component has rendered it
 * yet, so the page changes in the same commit that first shows the reader
 * signed out. Otherwise the guard of a signed-in page could see them signed
 * out first and send them to `/login?redirect=<that page>` instead.
 */
export function useLogout(redirectTo?: string) {
  const navigate = useNavigate();
  const { toast } = useToast();
  const { mutateAsync } = useLogoutMutation();

  const doLogout = async () => {
    try {
      await mutateAsync();
    } catch (err) {
      console.error("Failed to log out:", err);
      toast({
        title: "Failed to sign out",
        description: describeThrownError(err, "Please try again."),
        variant: "destructive",
      });
      return;
    }
    console.log("Logged out");
    if (redirectTo) {
      navigate(redirectTo, { flushSync: true });
    }
  };

  return doLogout;
}
