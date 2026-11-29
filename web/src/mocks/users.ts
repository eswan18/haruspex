import { http, HttpResponse, type HttpHandler } from "msw";

import type { AdminStats, VUser } from "@/api/types.gen";

import { adminStats } from "./builders";
import { users as fixtures } from "./fixtures";
import { apiPath, noContent } from "./http";

export interface UsersHandlerOptions {
  /** E31's body, and where E32 and E33 look. Default: the three fixture users. */
  list?: VUser[];
  stats?: AdminStats;
}

/** E31-E35. E32 answers `null` for an unknown id; E33 echoes the user with `deactivated_at` set or cleared. */
export function usersHandlers(options: UsersHandlerOptions = {}): HttpHandler[] {
  const list = options.list ?? [fixtures.admin, fixtures.member, fixtures.other];
  return [
    http.get(apiPath("/users"), () => HttpResponse.json(list)),
    http.get(apiPath("/users/:id"), ({ params }) =>
      HttpResponse.json(list.find((u) => u.id === Number(params.id)) ?? null),
    ),
    http.put(apiPath("/users/:id/active"), async ({ request, params }) => {
      const found = list.find((u) => u.id === Number(params.id));
      if (!found) return HttpResponse.json(null);
      const body = (await request.json()) as { active: boolean };
      return HttpResponse.json({
        ...found,
        deactivated_at: body.active ? null : new Date(),
      });
    }),
    http.patch(apiPath("/users/:id"), () => noContent()),
    http.get(apiPath("/stats"), () =>
      HttpResponse.json(options.stats ?? adminStats()),
    ),
  ];
}
