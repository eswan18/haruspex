import { http, HttpResponse, type HttpHandler } from "msw";

import type { CompetitionScore, UserScoreBreakdown } from "@/api/types.gen";

import { competitionScore, userScoreBreakdown } from "./builders";
import { apiPath } from "./http";

export interface ScoresHandlerOptions {
  scores?: CompetitionScore;
  /** What E47 returns for any user; default a one-forecast breakdown. */
  breakdown?: UserScoreBreakdown;
}

/**
 * E46-E47. `exclude_incomplete=true` drops the users in
 * `incomplete_user_ids` from both score arrays, as the server does.
 */
export function scoresHandlers(
  options: ScoresHandlerOptions = {},
): HttpHandler[] {
  const scores = options.scores ?? competitionScore;
  return [
    http.get(apiPath("/competitions/:id/scores"), ({ request }) => {
      const exclude =
        new URL(request.url).searchParams.get("exclude_incomplete") === "true";
      if (!exclude) return HttpResponse.json(scores);
      const keep = (userId: number) =>
        !scores.incomplete_user_ids.includes(userId);
      return HttpResponse.json({
        ...scores,
        overall_scores: scores.overall_scores.filter((s) => keep(s.user_id)),
        category_scores: scores.category_scores.filter((s) => keep(s.user_id)),
      } satisfies CompetitionScore);
    }),
    http.get(apiPath("/competitions/:id/scores/users/:userId"), ({ params }) =>
      HttpResponse.json(
        options.breakdown ?? userScoreBreakdown({ user_id: Number(params.userId) }),
      ),
    ),
  ];
}
