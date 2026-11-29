import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type {
  CompetitionMember,
  CountResponse,
  EligibleMember,
  MemberAdd,
  MemberRoleUpdate,
  RoleResponse,
  VCompetitionMember,
} from "../types.gen";
import type { QueryOptions } from "./options";

/*
 * Competition members (API.md §4.2). All member keys live under
 * `keys.competitions`, so `keys.competitions.all` refreshes the roster, the
 * count, the role, the eligible list and the competitions list at once.
 */

/** E7 `GET /competitions/{id}/members` (`getCompetitionMembers`): the roster, admins first; `[]` for outsiders. */
export function useCompetitionMembers(
  competitionId: number | undefined,
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.competitions.members(competitionId ?? -1),
    queryFn: ({ signal }) =>
      api.get<VCompetitionMember[]>(`/competitions/${competitionId}/members`, {
        signal,
      }),
    enabled: competitionId !== undefined && (options.enabled ?? true),
  });
}

/** E8 `GET /competitions/{id}/role` (`getCurrentUserRole`). */
export function useCurrentUserRole(
  competitionId: number | undefined,
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.competitions.role(competitionId ?? -1),
    queryFn: ({ signal }) =>
      api.get<RoleResponse>(`/competitions/${competitionId}/role`, { signal }),
    enabled: competitionId !== undefined && (options.enabled ?? true),
  });
}

/** E9 `GET /competitions/{id}/member-count` (`getMemberCount`). */
export function useMemberCount(
  competitionId: number | undefined,
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.competitions.memberCount(competitionId ?? -1),
    queryFn: ({ signal }) =>
      api.get<CountResponse>(`/competitions/${competitionId}/member-count`, {
        signal,
      }),
    enabled: competitionId !== undefined && (options.enabled ?? true),
  });
}

/** E10 `GET /competitions/{id}/eligible-members` (`getEligibleMembers`): active users not yet members. */
export function useEligibleMembers(
  competitionId: number | undefined,
  options: QueryOptions = {},
) {
  return useQuery({
    queryKey: keys.competitions.eligibleMembers(competitionId ?? -1),
    queryFn: ({ signal }) =>
      api.get<EligibleMember[]>(
        `/competitions/${competitionId}/eligible-members`,
        { signal },
      ),
    enabled: competitionId !== undefined && (options.enabled ?? true),
  });
}

/** E11 `POST /competitions/{id}/members` (`addCompetitionMemberById`). Returns the new row. */
export const addCompetitionMemberById = (input: {
  competition_id: number;
  member: MemberAdd;
}) =>
  api.post<CompetitionMember>(
    `/competitions/${input.competition_id}/members`,
    input.member,
  );
export const addCompetitionMemberByIdInvalidates = [
  keys.competitions.all,
  keys.stats.all,
] as const;

/** E12 `DELETE /competitions/{id}/members/{user_id}` (`removeCompetitionMember`). 204. */
export const removeCompetitionMember = (input: {
  competition_id: number;
  user_id: number;
}) =>
  api.delete(
    `/competitions/${input.competition_id}/members/${input.user_id}`,
  );
export const removeCompetitionMemberInvalidates = [
  keys.competitions.all,
  keys.stats.all,
] as const;

/** E13 `PATCH /competitions/{id}/members/{user_id}` (`updateMemberRole`). 204. */
export const updateMemberRole = (input: {
  competition_id: number;
  user_id: number;
  update: MemberRoleUpdate;
}) =>
  api.patch(
    `/competitions/${input.competition_id}/members/${input.user_id}`,
    input.update,
  );
export const updateMemberRoleInvalidates = [
  keys.competitions.all,
  keys.stats.all,
] as const;
