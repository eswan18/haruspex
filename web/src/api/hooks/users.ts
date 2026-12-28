import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type {
  AdminStats,
  UserActiveUpdate,
  UserTestUpdate,
  UserUpdate,
  VUser,
} from "../types.gen";
import type { QueryOptions } from "./options";

/** The sort keys E31 accepts (API.md §1.6). */
export type UserSortKey =
  | "id"
  | "name"
  | "email"
  | "username"
  | "is_admin"
  | "created_at"
  | "updated_at"
  | "deactivated_at";

export interface UserListFilters {
  sort?: UserSortKey;
  order?: "asc" | "desc";
}

/** E31 `GET /users` (`getUsers`): site admins only; order unspecified unless `sort` is given. */
export function useUsers(
  filters: UserListFilters = {},
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.users.list(filters),
    queryFn: ({ signal }) =>
      api.get<VUser[]>("/users", { query: { ...filters }, signal }),
    enabled: options.enabled ?? true,
  });
}

/** E32 `GET /users/{id}` (`getUserById`): site admins only; `null` (a 200) when there is no such user. */
export function useUser(id: number | undefined, options: QueryOptions = {}) {
  return useQuery({
    queryKey: keys.users.detail(id ?? -1),
    queryFn: ({ signal }) =>
      api.get<VUser | null>(`/users/${id}`, { signal }),
    enabled: id !== undefined && (options.enabled ?? true),
  });
}

/** E33 `PUT /users/{id}/active` (`setUserActive`): returns the re-read user, or `null` for an unknown id. */
export const setUserActive = (input: {
  id: number;
  update: UserActiveUpdate;
}) => api.put<VUser | null>(`/users/${input.id}/active`, input.update);
// E31, E32, E10 (under competitions), E35 and E48.
export const setUserActiveInvalidates = [
  keys.users.all,
  keys.competitions.all,
  keys.stats.all,
  keys.announcements.all,
] as const;

/** E57 `PUT /users/{id}/test`: mark or unmark a test account; returns the re-read user. */
export const setUserIsTest = (input: { id: number; update: UserTestUpdate }) =>
  api.put<VUser>(`/users/${input.id}/test`, input.update);
// E31, E32, E35 and E48. Wherever else the mark is shown it is read from E31
// (components/test-mark.tsx).
export const setUserIsTestInvalidates = [
  keys.users.all,
  keys.stats.all,
  keys.announcements.all,
] as const;

/**
 * E34 `PATCH /users/{id}` (`updateUser`): one's own name only. 204. Any other
 * member, `email` included, refuses the whole update ("You cannot update the
 * following fields: …"); email comes only from the identity provider.
 */
export const updateUser = (input: { id: number; update: UserUpdate }) =>
  api.patch(`/users/${input.id}`, input.update);
// E51, E31, E32; rosters show names, so competitions too.
export const updateUserInvalidates = [
  keys.me,
  keys.users.all,
  keys.competitions.all,
] as const;

/** E35 `GET /stats` (`getAdminStats`): site admins only. */
export function useAdminStats(options: QueryOptions = {}) {
  return useQuery({
    queryKey: keys.stats.admin(),
    queryFn: ({ signal }) => api.get<AdminStats>("/stats", { signal }),
    enabled: options.enabled ?? true,
  });
}
