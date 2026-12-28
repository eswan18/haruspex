import { setUserIsTest, setUserIsTestInvalidates } from "@/api/hooks/users";
import type { VUser } from "@/api/types.gen";
import { useServerAction } from "@/hooks/use-server-action";

/**
 * The act of marking an account as a test account, or unmarking it, for the
 * roster's menu and the account sheet alike.
 *
 * It asks nothing first, unlike closing an account: it takes nothing away from
 * whoever holds the account, and the same item puts it back.
 */
export function useTestAccount(user: VUser) {
  const { execute, isLoading } = useServerAction(setUserIsTest, {
    invalidates: setUserIsTestInvalidates,
    successMessage: user.is_test
      ? `${user.name} is no longer a test account`
      : `${user.name} is now a test account`,
  });
  return {
    label: user.is_test ? "Unmark as test account" : "Mark as test account",
    toggle: () => execute({ id: user.id, update: { is_test: !user.is_test } }),
    isLoading,
  };
}
