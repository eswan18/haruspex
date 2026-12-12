import { http, type HttpHandler } from "msw";

import { apiError, apiPath, noContent } from "./http";

/** An E27 outcome the server accepts the shape of: both members present. */
function isOptionOutcome(item: unknown): boolean {
  if (typeof item !== "object" || item === null) return false;
  const { option_id, outcome } = item as Record<string, unknown>;
  return typeof option_id === "number" && typeof outcome === "boolean";
}

/**
 * E27-E29: every one answers 204, except E27 for an outcome without its
 * option id or outcome, which the server refuses (API.md §1.4) rather than
 * read as false. Use `failEndpoint` for the other refusals.
 */
export function resolutionsHandlers(): HttpHandler[] {
  return [
    http.put(apiPath("/props/:id/resolution"), async ({ request }) => {
      const body = (await request.json().catch(() => null)) as {
        outcomes?: unknown;
      } | null;
      if (Array.isArray(body?.outcomes) && !body.outcomes.every(isOptionOutcome)) {
        return apiError(400, "VALIDATION_ERROR", "Invalid request body");
      }
      return noContent();
    }),
    http.delete(apiPath("/props/:id/resolution"), () => noContent()),
    http.delete(apiPath("/resolutions/:id"), () => noContent()),
  ];
}
