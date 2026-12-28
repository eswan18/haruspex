import { useMe } from "@/api/hooks/session";
import { useUsers } from "@/api/hooks/users";

/**
 * Whether a user is a test account, as far as the reader may know.
 *
 * Only a site admin may: the mark lives on the user directory (E31), which is
 * theirs alone, and no other response says it of somebody else. For anyone
 * else this is false and asks nothing. That includes an admin impersonating
 * someone, who sees what that person sees; `isAdmin` is checked again on the
 * way out because a disabled query still hands back whatever is in the cache.
 */
function useIsTestAccount(userId: number): boolean {
  const { user } = useMe();
  const isAdmin = user?.is_admin === true;
  const directory = useUsers({}, { enabled: isAdmin });
  return (
    isAdmin &&
    (directory.data?.some((u) => u.id === userId && u.is_test) ?? false)
  );
}

/**
 * The word "Test" after a test account's name, for site admins; nothing for
 * everyone else, and nothing while the directory is loading or if it cannot be
 * read: it is an aside, never worth an error on somebody else's page.
 *
 * Styled in globals.css rather than on a sheet, since it is printed on several
 * and inside a dialog.
 */
export function TestMark({ userId }: { userId: number }) {
  if (!useIsTestAccount(userId)) return null;
  return (
    <>
      {" "}
      <span className="riso-test">Test</span>
    </>
  );
}
