import { http, type HttpHandler } from "msw";

import { apiPath, noContent } from "./http";

/** E27-E29: every one answers 204. Use `failEndpoint` for the refusals. */
export function resolutionsHandlers(): HttpHandler[] {
  return [
    http.put(apiPath("/props/:id/resolution"), () => noContent()),
    http.delete(apiPath("/props/:id/resolution"), () => noContent()),
    http.delete(apiPath("/resolutions/:id"), () => noContent()),
  ];
}
