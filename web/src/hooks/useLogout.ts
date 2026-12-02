import { useNavigate } from "react-router";

import { useLogoutMutation } from "@/api/hooks/session";

/**
 * Sign out, then optionally go somewhere. Same call as the old hook:
 * `const logout = useLogout("/login")`.
 *
 * As before: `POST /logout`, a console line, `/me` re-read, then the
 * navigation, and no toast. Unlike before, sign-out expires every session
 * cookie, not only `token` (DECISIONS.md, 36), and a failed request is
 * logged rather than left as an unhandled rejection; the reader stays where
 * they are, signed in, either way.
 *
 * The navigation is committed synchronously (`flushSync`): when the mutation
 * resolves, the new `/me` is in the cache but no component has rendered it
 * yet, so the page changes in the same commit that first shows the reader
 * signed out. Otherwise the guard of a signed-in page could see them signed
 * out first and send them to `/login?redirect=<that page>` instead.
 */
export function useLogout(redirectTo?: string) {
  const navigate = useNavigate();
  const { mutateAsync } = useLogoutMutation();

  const doLogout = async () => {
    try {
      await mutateAsync();
    } catch (err) {
      console.error("Failed to log out:", err);
      return;
    }
    console.log("Logged out");
    if (redirectTo) {
      navigate(redirectTo, { flushSync: true });
    }
  };

  return doLogout;
}
