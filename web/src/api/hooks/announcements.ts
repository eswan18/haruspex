import { useQuery } from "@tanstack/react-query";

import { api } from "../client";
import { keys } from "../keys";
import type {
  AnnouncementResult,
  AnnouncementSend,
  CountResponse,
  ManualEmailResult,
  ManualEmailSend,
} from "../types.gen";
import type { QueryOptions } from "./options";

/** E48 `GET /announcements/audience-size` (`getAnnouncementAudienceSize`): site admins only. */
export function useAnnouncementAudienceSize(options: QueryOptions = {}) {
  return useQuery({
    queryKey: keys.announcements.audienceSize(),
    queryFn: ({ signal }) =>
      api.get<CountResponse>("/announcements/audience-size", { signal }),
    enabled: options.enabled ?? true,
  });
}

/** E49 `POST /announcements` (`sendAnnouncement`): `test: true` sends to the caller only. */
export const sendAnnouncement = (input: AnnouncementSend) =>
  api.post<AnnouncementResult>("/announcements", input);
/** Nothing the reader sees changes: the mail goes out and no read depends on it. */
export const sendAnnouncementInvalidates = [] as const;

/** E50 `POST /users/{id}/email` (`sendManualEmail`). */
export const sendManualEmail = (input: {
  user_id: number;
  email: ManualEmailSend;
}) =>
  api.post<ManualEmailResult>(`/users/${input.user_id}/email`, input.email);
export const sendManualEmailInvalidates = [] as const;

/**
 * E48 as a plain call, for a caller that wants the count fresh at one moment
 * (the announcement form counts when it asks "send to everyone?" so the
 * number in the dialog is the real one) rather than from a cache.
 */
export const getAnnouncementAudienceSize = () =>
  api.get<CountResponse>("/announcements/audience-size");
