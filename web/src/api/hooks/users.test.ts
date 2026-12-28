import { describe, expect, it } from "vitest";

import { adminStats } from "@/mocks/builders";
import { users as fixtures } from "@/mocks/fixtures";
import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { keys } from "../keys";
import {
  setUserActive,
  setUserActiveInvalidates,
  setUserIsTest,
  setUserIsTestInvalidates,
  updateUser,
  updateUserInvalidates,
  useAdminStats,
  useUser,
  useUsers,
} from "./users";
import { failure, queryError, renderIdle, runQuery, serve } from "./test-utils";

describe("user reads", () => {
  it("E31 GETs /users and revives dates", async () => {
    const calls = serve("get", "/users", [fixtures.admin, fixtures.member]);
    const result = await runQuery(() => useUsers());
    expect(calls).toMatchObject([{ method: "GET", path: "/users", search: "" }]);
    expect(result.data?.[0]?.created_at).toBeInstanceOf(Date);
    expect(result.data?.[0]?.deactivated_at).toBeNull();
  });

  it("E31 writes sort and order", async () => {
    const calls = serve("get", "/users", []);
    await runQuery(() => useUsers({ sort: "created_at", order: "desc" }));
    expect(calls[0]?.search).toBe("?sort=created_at&order=desc");
  });

  it("E31 surfaces the refusal", async () => {
    server.use(failEndpoint("get", "/users", 403, "UNAUTHORIZED", "Only admins can view users"));
    const error = queryError(await runQuery(() => useUsers()));
    expect(error).toMatchObject({
      status: 403,
      code: "UNAUTHORIZED",
      message: "Only admins can view users",
    });
  });

  it("E32 GETs /users/{id}", async () => {
    const deactivated = { ...fixtures.other, deactivated_at: new Date("2026-05-01T00:00:00Z") };
    const calls = serve("get", "/users/3", deactivated);
    const result = await runQuery(() => useUser(3));
    expect(calls).toMatchObject([{ method: "GET", path: "/users/3" }]);
    expect(result.data?.deactivated_at).toBeInstanceOf(Date);
  });

  it("E32 passes a null user through, and waits for an id", async () => {
    serve("get", "/users/99", null);
    const result = await runQuery(() => useUser(99));
    expect(result.data).toBeNull();
    expect(renderIdle(() => useUser(undefined)).current.fetchStatus).toBe("idle");
  });

  it("E35 GETs /stats and revives as_of and every period start", async () => {
    const calls = serve("get", "/stats", adminStats());
    const result = await runQuery(() => useAdminStats());
    expect(calls).toMatchObject([{ method: "GET", path: "/stats" }]);
    const stats = result.data;
    expect(stats?.as_of).toBeInstanceOf(Date);
    expect(stats?.signups_by_month[0]?.start).toBeInstanceOf(Date);
    expect(stats?.forecasters_by_week[0]?.start).toBeInstanceOf(Date);
    expect(stats?.active_users.daily[0]?.start).toBeInstanceOf(Date);
    expect(stats?.active_users.weekly[0]?.start).toBeInstanceOf(Date);
    expect(stats?.active_users.monthly[0]?.start).toBeInstanceOf(Date);
    // Not a date key: stays what the server sent.
    expect(typeof stats?.competitions.rows[0]?.name).toBe("string");
  });
});

describe("user writes", () => {
  it("E33 PUTs { active } and returns the user with revived dates", async () => {
    const calls = serve("put", "/users/3/active", {
      ...fixtures.other,
      deactivated_at: new Date("2026-06-01T00:00:00Z"),
    });
    const user = await setUserActive({ id: 3, update: { active: false } });
    expect(calls).toMatchObject([
      { method: "PUT", path: "/users/3/active", body: { active: false } },
    ]);
    expect(user?.deactivated_at).toBeInstanceOf(Date);
  });

  it("E33 returns null for an unknown user", async () => {
    serve("put", "/users/99/active", null);
    await expect(setUserActive({ id: 99, update: { active: true } })).resolves.toBeNull();
  });

  it("E57 PUTs { is_test } and returns the user", async () => {
    const calls = serve("put", "/users/3/test", { ...fixtures.other, is_test: true });
    const user = await setUserIsTest({ id: 3, update: { is_test: true } });
    expect(calls).toMatchObject([{ method: "PUT", path: "/users/3/test", body: { is_test: true } }]);
    expect(user.is_test).toBe(true);
    expect(setUserIsTestInvalidates).toEqual([keys.users.all, keys.stats.all, keys.announcements.all]);
  });

  it("E34 PATCHes /users/{id}", async () => {
    const calls = serve("patch", "/users/2");
    await updateUser({ id: 2, update: { name: "Mel M." } });
    expect(calls).toMatchObject([{ method: "PATCH", path: "/users/2", body: { name: "Mel M." } }]);
  });

  it("E34 surfaces the refusal of email, which UserUpdate no longer declares", async () => {
    server.use(
      failEndpoint(
        "patch",
        "/users/2",
        400,
        "VALIDATION_ERROR",
        "You cannot update the following fields: email",
      ),
    );
    const error = await failure(() =>
      updateUser({
        id: 2,
        update: {
          // @ts-expect-error UserUpdate has no email member: the server refuses it.
          email: "x@example.com",
        },
      }),
    );
    expect(error).toMatchObject({
      status: 400,
      code: "VALIDATION_ERROR",
      message: "You cannot update the following fields: email",
    });
  });

  it("invalidations cover the users, the session and the stats", () => {
    expect(setUserActiveInvalidates).toContainEqual(keys.users.all);
    expect(setUserActiveInvalidates).toContainEqual(keys.stats.all);
    expect(setUserActiveInvalidates).toContainEqual(keys.announcements.all);
    expect(setUserActiveInvalidates).toContainEqual(keys.competitions.all);
    expect(updateUserInvalidates).toContainEqual(keys.me);
    expect(updateUserInvalidates).toContainEqual(keys.users.all);
  });
});
