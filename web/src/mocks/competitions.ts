import { http, HttpResponse, type HttpHandler } from "msw";

import type { Competition, CompetitionWithRole } from "@/api/types.gen";

import { competitionList, competitions as fixtures } from "./fixtures";
import { apiError, apiPath, noContent } from "./http";

export interface CompetitionsHandlerOptions {
  /** E1's body. Default: the three fixture competitions. */
  list?: CompetitionWithRole[];
  /** E2's body. Default: the private fixture competition. */
  writable?: Competition[];
}

/**
 * E1-E6. E1 is also answered by `sessionHandlers` (the navbar needs it);
 * whichever is earlier in the list wins, so a test that wants a different
 * list passes `list` here via `server.use`. E3 finds the id in `list` and
 * answers 404 "Competition not found" otherwise.
 */
export function competitionsHandlers(
  options: CompetitionsHandlerOptions = {},
): HttpHandler[] {
  const list = options.list ?? competitionList;
  const writable = options.writable ?? [fixtures.private];
  return [
    http.get(apiPath("/competitions"), () => HttpResponse.json(list)),
    http.get(apiPath("/competitions/writable"), () =>
      HttpResponse.json(writable),
    ),
    http.get(apiPath("/competitions/:id"), ({ params }) => {
      if (!/^\d+$/.test(String(params.id))) return;
      const found = list.find((c) => c.id === Number(params.id));
      if (!found) return apiError(404, "NOT_FOUND", "Competition not found");
      // E3 returns the plain row, without `role` / `can_add_props`.
      const row: Competition = {
        id: found.id,
        name: found.name,
        forecasts_open_date: found.forecasts_open_date,
        forecasts_close_date: found.forecasts_close_date,
        end_date: found.end_date,
        is_private: found.is_private,
        created_by_user_id: found.created_by_user_id,
        created_at: found.created_at,
        updated_at: found.updated_at,
      };
      return HttpResponse.json(row);
    }),
    http.post(apiPath("/competitions"), () => noContent()),
    http.patch(apiPath("/competitions/:id"), () => noContent()),
    http.delete(apiPath("/competitions/:id"), () => noContent()),
  ];
}
