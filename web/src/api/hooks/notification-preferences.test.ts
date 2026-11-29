import { describe, expect, it } from "vitest";

import { notificationPreferences } from "@/mocks/builders";
import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { keys } from "../keys";
import {
  setNotificationPreference,
  setNotificationPreferenceInvalidates,
  useNotificationPreferences,
} from "./notification-preferences";
import { failure, queryError, runQuery, serve } from "./test-utils";

describe("notification preferences", () => {
  it("E44 GETs /me/notification-preferences", async () => {
    const calls = serve("get", "/me/notification-preferences", notificationPreferences);
    const result = await runQuery(() => useNotificationPreferences());
    expect(calls).toMatchObject([
      { method: "GET", path: "/me/notification-preferences", search: "" },
    ]);
    expect(result.data).toEqual(notificationPreferences);
  });

  it("E44 surfaces a 401 as an ApiError", async () => {
    server.use(
      failEndpoint(
        "get",
        "/me/notification-preferences",
        401,
        "UNAUTHORIZED",
        "You must be signed in to read your notification settings",
      ),
    );
    const error = queryError(await runQuery(() => useNotificationPreferences()));
    expect(error).toMatchObject({ status: 401, code: "UNAUTHORIZED" });
  });

  it("E45 PUTs { enabled } to the type's own path, dots and all", async () => {
    const calls = serve("put", "/me/notification-preferences/competition.prop_added");
    await setNotificationPreference({ type: "competition.prop_added", enabled: false });
    expect(calls).toMatchObject([
      {
        method: "PUT",
        path: "/me/notification-preferences/competition.prop_added",
        contentType: "application/json",
        body: { enabled: false },
      },
    ]);
  });

  it("E45 surfaces 'cannot be turned off'", async () => {
    server.use(
      failEndpoint(
        "put",
        "/me/notification-preferences/admin.announcement",
        400,
        "VALIDATION_ERROR",
        "That notification cannot be turned off",
      ),
    );
    const error = await failure(() =>
      setNotificationPreference({ type: "admin.announcement", enabled: false }),
    );
    expect(error.message).toBe("That notification cannot be turned off");
  });

  it("invalidates the preferences, the stats and the announcement audience", () => {
    expect(setNotificationPreferenceInvalidates).toEqual([
      keys.notificationPreferences.all,
      keys.stats.all,
      keys.announcements.all,
    ]);
  });
});
