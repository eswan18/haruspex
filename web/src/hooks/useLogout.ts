import { useNavigate } from "react-router";

import { useLogoutMutation } from "@/api/hooks/session";

/**
 * Sign out, then optionally go somewhere. Same call as the old hook:
 * `const logout = useLogout("/login")`.
 *
 * As before: `POST /logout` (which clears the `token` cookie only), a
 * console line, `/me` re-read, then the navigation, and no toast. Unlike
 * before, a failed request is logged rather than left as an unhandled
 * rejection; the reader stays where they are, signed in, either way.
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
      navigate(redirectTo);
    }
  };

  return doLogout;
}
