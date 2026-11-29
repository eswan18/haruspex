import { http, HttpResponse, type HttpHandler } from "msw";

import type { NotificationPreferences } from "@/api/types.gen";

import { notificationPreferences } from "./builders";
import { apiPath, noContent } from "./http";

/** E44-E45. */
export function notificationPreferencesHandlers(
  preferences: NotificationPreferences = notificationPreferences,
): HttpHandler[] {
  return [
    http.get(apiPath("/me/notification-preferences"), () =>
      HttpResponse.json(preferences),
    ),
    http.put(apiPath("/me/notification-preferences/:type"), () => noContent()),
  ];
}
