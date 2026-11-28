import { http, HttpResponse, type HttpHandler } from "msw";

import type { OptionalNotificationType } from "@/api/types.gen";

import { apiError, apiPath } from "./http";

const TYPES: readonly string[] = [
  "competition.member_added",
  "competition.prop_added",
  "admin.announcement",
] satisfies OptionalNotificationType[];

/**
 * E56. A token is `{user_id}:{type}:{hmac}`; this accepts any whose type is
 * optional and answers 400 "This unsubscribe link is not valid." otherwise
 * (as for a missing `t`). It checks no signature.
 */
export function unsubscribeHandlers(): HttpHandler[] {
  return [
    http.get(apiPath("/unsubscribe-preview"), ({ request }) => {
      const token = new URL(request.url).searchParams.get("t") ?? "";
      const type = token.split(":")[1];
      if (!type || !TYPES.includes(type)) {
        return apiError(
          400,
          "VALIDATION_ERROR",
          "This unsubscribe link is not valid.",
        );
      }
      return HttpResponse.json({ type });
    }),
  ];
}
