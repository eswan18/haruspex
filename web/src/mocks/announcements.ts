import { http, HttpResponse, type HttpHandler } from "msw";

import type { AnnouncementSend } from "@/api/types.gen";

import { apiPath } from "./http";

export interface AnnouncementsHandlerOptions {
  /** E48's count. Default 9. */
  audience?: number;
}

/** E48-E50. E49 reports everyone queued (1 for a test send); E50 echoes a made-up address. */
export function announcementsHandlers(
  options: AnnouncementsHandlerOptions = {},
): HttpHandler[] {
  const audience = options.audience ?? 9;
  return [
    http.get(apiPath("/announcements/audience-size"), () =>
      HttpResponse.json({ count: audience }),
    ),
    http.post(apiPath("/announcements"), async ({ request }) => {
      const body = (await request.json()) as AnnouncementSend;
      return HttpResponse.json({ queued: body.test ? 1 : audience, failed: 0 });
    }),
    http.post(apiPath("/users/:id/email"), ({ params }) =>
      HttpResponse.json({ email: `user${String(params.id)}@example.com` }),
    ),
  ];
}
