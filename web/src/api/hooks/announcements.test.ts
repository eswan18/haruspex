import { describe, expect, it } from "vitest";

import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import {
  sendAnnouncement,
  sendAnnouncementInvalidates,
  sendManualEmail,
  sendManualEmailInvalidates,
  useAnnouncementAudienceSize,
} from "./announcements";
import { failure, queryError, runQuery, serve } from "./test-utils";

describe("announcements and manual email", () => {
  it("E48 GETs the audience size", async () => {
    const calls = serve("get", "/announcements/audience-size", { count: 12 });
    const result = await runQuery(() => useAnnouncementAudienceSize());
    expect(calls).toMatchObject([
      { method: "GET", path: "/announcements/audience-size", search: "" },
    ]);
    expect(result.data).toEqual({ count: 12 });
  });

  it("E48 surfaces the refusal", async () => {
    server.use(
      failEndpoint("get", "/announcements/audience-size", 403, "UNAUTHORIZED", "Only admins can send announcements"),
    );
    const error = queryError(await runQuery(() => useAnnouncementAudienceSize()));
    expect(error).toMatchObject({ status: 403, message: "Only admins can send announcements" });
  });

  it("E49 POSTs the announcement and returns the counts", async () => {
    const calls = serve("post", "/announcements", { queued: 3, failed: 1 });
    const result = await sendAnnouncement({
      subject: "Season two",
      body: "It starts **Monday**.",
      button_label: "Open",
      button_link: "/competitions",
      test: false,
    });
    expect(result).toEqual({ queued: 3, failed: 1 });
    expect(calls).toMatchObject([
      {
        method: "POST",
        path: "/announcements",
        body: {
          subject: "Season two",
          body: "It starts **Monday**.",
          button_label: "Open",
          button_link: "/competitions",
          test: false,
        },
      },
    ]);
  });

  it("E49 surfaces a validation message", async () => {
    server.use(
      failEndpoint("post", "/announcements", 400, "VALIDATION_ERROR", "Subject and body are both required"),
    );
    const error = await failure(() => sendAnnouncement({ subject: "", body: "", test: true }));
    expect(error).toMatchObject({
      code: "VALIDATION_ERROR",
      message: "Subject and body are both required",
    });
  });

  it("E50 POSTs to /users/{id}/email and returns the address", async () => {
    const calls = serve("post", "/users/3/email", { email: "olu.other@example.com" });
    const result = await sendManualEmail({
      user_id: 3,
      email: { subject: "Hello", body: "Hi Olu" },
    });
    expect(result).toEqual({ email: "olu.other@example.com" });
    expect(calls).toMatchObject([
      { method: "POST", path: "/users/3/email", body: { subject: "Hello", body: "Hi Olu" } },
    ]);
  });

  it("E50 surfaces a 404 and a send failure", async () => {
    server.use(failEndpoint("post", "/users/9/email", 404, "NOT_FOUND", "User not found"));
    const notFound = await failure(() =>
      sendManualEmail({ user_id: 9, email: { subject: "s", body: "b" } }),
    );
    expect(notFound).toMatchObject({ status: 404, code: "NOT_FOUND", message: "User not found" });

    server.use(failEndpoint("post", "/users/3/email", 500, "UNKNOWN_ERROR", "Failed to send email"));
    const failed = await failure(() =>
      sendManualEmail({ user_id: 3, email: { subject: "s", body: "b" } }),
    );
    expect(failed).toMatchObject({ status: 500, code: "UNKNOWN_ERROR" });
  });

  it("invalidate nothing", () => {
    expect(sendAnnouncementInvalidates).toEqual([]);
    expect(sendManualEmailInvalidates).toEqual([]);
  });
});
