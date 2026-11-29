import { http, HttpResponse, type HttpHandler } from "msw";

import type {
  CompetitionRole,
  EligibleMember,
  VCompetitionMember,
} from "@/api/types.gen";

import {
  competitionMember,
  eligibleMembers as defaultEligible,
  memberList as defaultMembers,
} from "./builders";
import { apiPath, noContent } from "./http";

export interface MembersHandlerOptions {
  /** E7's body, whatever the competition id. */
  members?: VCompetitionMember[];
  /** E8's role for the reader. Default `null` (not a member). */
  role?: CompetitionRole | null;
  /** E9's count. Default: the length of `members`. */
  count?: number;
  /** E10's body. */
  eligible?: EligibleMember[];
}

/** E7-E13. E11 echoes the posted user and role as the new `CompetitionMember`. */
export function competitionMembersHandlers(
  options: MembersHandlerOptions = {},
): HttpHandler[] {
  const members = options.members ?? defaultMembers;
  return [
    http.get(apiPath("/competitions/:id/members"), () =>
      HttpResponse.json(members),
    ),
    http.get(apiPath("/competitions/:id/role"), () =>
      HttpResponse.json({ role: options.role ?? null }),
    ),
    http.get(apiPath("/competitions/:id/member-count"), () =>
      HttpResponse.json({ count: options.count ?? members.length }),
    ),
    http.get(apiPath("/competitions/:id/eligible-members"), () =>
      HttpResponse.json(options.eligible ?? defaultEligible),
    ),
    http.post(apiPath("/competitions/:id/members"), async ({ request, params }) => {
      const body = (await request.json()) as {
        user_id: number;
        role: CompetitionRole;
      };
      return HttpResponse.json(
        competitionMember({
          competition_id: Number(params.id),
          user_id: body.user_id,
          role: body.role,
        }),
      );
    }),
    http.delete(apiPath("/competitions/:id/members/:userId"), () =>
      noContent(),
    ),
    http.patch(apiPath("/competitions/:id/members/:userId"), () => noContent()),
  ];
}
