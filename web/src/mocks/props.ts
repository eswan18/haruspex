import { http, HttpResponse, type HttpHandler } from "msw";

import type { PropWithOptions, VProp } from "@/api/types.gen";

import { propList, propWithOptionsFor } from "./builders";
import { users } from "./fixtures";
import { withoutHeldBackAverages, type MockReader } from "./held-back";
import { apiPath, noContent } from "./http";

export interface PropsHandlerOptions {
  /** Who is asking (see `forecastsHandlers`). Default: the ordinary member. */
  user?: MockReader;
  /** E14's rows before filtering. Default: the four fixture props. */
  list?: VProp[];
  /** What E15 returns for an id. Default: the fixture prop with its options, else `null`. */
  byId?: (propId: number) => PropWithOptions | null;
  /** E16's `prop_id`. */
  createdId?: number;
}

/** True when `value` is in the repeated query parameter `name` (`"null"` means a null). */
function matches(
  url: URL,
  name: string,
  value: number | null,
): boolean {
  const wanted = url.searchParams.getAll(name);
  if (wanted.length === 0) return true;
  return wanted.includes(value === null ? "null" : String(value));
}

/**
 * E14-E18. E14 applies the `competition_id` and `user_id` filters (repeated
 * values ORed, `null` literal honoured) to `list`, so a page that filters
 * sees what the server would send. E15 sends no average for a prop still open.
 */
export function propsHandlers(options: PropsHandlerOptions = {}): HttpHandler[] {
  const list = options.list ?? propList;
  const byId = options.byId ?? propWithOptionsFor;
  const reader = options.user ?? users.member;
  return [
    http.get(apiPath("/props"), ({ request }) => {
      const url = new URL(request.url);
      return HttpResponse.json(
        list.filter(
          (p) =>
            matches(url, "competition_id", p.competition_id) &&
            matches(url, "user_id", p.prop_user_id),
        ),
      );
    }),
    http.get(apiPath("/props/:id"), ({ params }) => {
      // `/props/with-forecasts` is a sibling literal, answered elsewhere.
      if (!/^\d+$/.test(String(params.id))) return;
      const prop = byId(Number(params.id));
      return HttpResponse.json(prop && withoutHeldBackAverages(prop, reader));
    }),
    http.post(apiPath("/props"), () =>
      HttpResponse.json({ prop_id: options.createdId ?? 100 }),
    ),
    http.patch(apiPath("/props/:id"), () => noContent()),
    http.delete(apiPath("/props/:id"), () => noContent()),
    // E19
    http.put(apiPath("/props/:id/options"), () => noContent()),
  ];
}
