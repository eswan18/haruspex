import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type {
  NotificationPreferences,
  OptionalNotificationType,
} from "../types.gen";
import type { QueryOptions } from "./options";

/** E44 `GET /me/notification-preferences` (`getNotificationPreferences`). Signed in only. */
export function useNotificationPreferences(options: QueryOptions = {}) {
  return useQuery({
    queryKey: keys.notificationPreferences.mine(),
    queryFn: ({ signal }) =>
      api.get<NotificationPreferences>("/me/notification-preferences", {
        signal,
      }),
    enabled: options.enabled ?? true,
  });
}

/** E45 `PUT /me/notification-preferences/{type}` (`setNotificationPreference`). 204. */
export const setNotificationPreference = (input: {
  type: OptionalNotificationType;
  enabled: boolean;
}) =>
  api.put(`/me/notification-preferences/${encodeURIComponent(input.type)}`, {
    enabled: input.enabled,
  });
// E44, E35 (opt-out counts) and E48 (audience size).
export const setNotificationPreferenceInvalidates = [
  keys.notificationPreferences.all,
  keys.stats.all,
  keys.announcements.all,
] as const;
