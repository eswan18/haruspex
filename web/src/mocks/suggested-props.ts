import { http, HttpResponse, type HttpHandler } from "msw";

import type { VSuggestedProp } from "@/api/types.gen";

import { suggestedPropList } from "./builders";
import { apiPath, noContent } from "./http";

/** E36-E39. E37 answers `null` for an unknown id. */
export function suggestedPropsHandlers(
  list: VSuggestedProp[] = suggestedPropList,
): HttpHandler[] {
  return [
    http.get(apiPath("/suggested-props"), () => HttpResponse.json(list)),
    http.get(apiPath("/suggested-props/:id"), ({ params }) =>
      HttpResponse.json(list.find((s) => s.id === Number(params.id)) ?? null),
    ),
    http.post(apiPath("/suggested-props"), () => noContent()),
    http.put(apiPath("/suggested-props/:id/status"), () => noContent()),
  ];
}
