import { http, HttpResponse, type HttpHandler } from "msw";

import type { VFeatureFlag } from "@/api/types.gen";

import { featureFlagList } from "./builders";
import { apiPath, noContent } from "./http";

/**
 * E41-E43 (E40 is `sessionHandlers`', because the shell asks it). E42
 * answers `{ id: 300 }`.
 */
export function featureFlagsHandlers(
  list: VFeatureFlag[] = featureFlagList,
): HttpHandler[] {
  return [
    http.get(apiPath("/feature-flags"), () => HttpResponse.json(list)),
    http.post(apiPath("/feature-flags"), () => HttpResponse.json({ id: 300 })),
    http.patch(apiPath("/feature-flags/:id"), () => noContent()),
  ];
}
