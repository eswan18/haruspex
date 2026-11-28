import { useMe } from "@/api/hooks/session";

/**
 * The old hook's name and shape, over `useMe` (E51), so ported components
 * keep their import. `user` is `undefined` while loading, `null` when nobody
 * is signed in. `mutate` re-reads `/me`, as SWR's did.
 */
export function useCurrentUser() {
  const { user, isLoading, error, refetch } = useMe();
  return { user, isLoading, error, mutate: refetch };
}
