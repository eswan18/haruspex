import { describe, expect, it } from "vitest";

import { competitionMember, memberList } from "@/mocks/builders";
import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { keys } from "../keys";
import {
  addCompetitionMemberById,
  addCompetitionMemberByIdInvalidates,
  removeCompetitionMember,
  removeCompetitionMemberInvalidates,
  updateMemberRole,
  updateMemberRoleInvalidates,
  useCompetitionMembers,
  useCurrentUserRole,
  useEligibleMembers,
  useMemberCount,
} from "./competition-members";
import { failure, queryError, renderIdle, runQuery, serve } from "./test-utils";

describe("competition member reads", () => {
  it("E7 GETs the roster and revives its dates", async () => {
    const calls = serve("get", "/competitions/2/members", memberList);
    const result = await runQuery(() => useCompetitionMembers(2));
    expect(calls).toMatchObject([{ method: "GET", path: "/competitions/2/members" }]);
    expect(result.data?.[0]?.membership_created_at).toBeInstanceOf(Date);
    expect(result.data?.[0]?.membership_updated_at).toBeInstanceOf(Date);
  });

  it("E7 waits for an id", () => {
    expect(renderIdle(() => useCompetitionMembers(undefined)).current.fetchStatus).toBe("idle");
  });

  it("E8 GETs the role", async () => {
    const calls = serve("get", "/competitions/2/role", { role: "admin" });
    const result = await runQuery(() => useCurrentUserRole(2));
    expect(calls).toMatchObject([{ method: "GET", path: "/competitions/2/role" }]);
    expect(result.data).toEqual({ role: "admin" });
  });

  it("E9 GETs the member count", async () => {
    const calls = serve("get", "/competitions/2/member-count", { count: 4 });
    const result = await runQuery(() => useMemberCount(2));
    expect(calls).toMatchObject([{ method: "GET", path: "/competitions/2/member-count" }]);
    expect(result.data).toEqual({ count: 4 });
  });

  it("E10 GETs the eligible members", async () => {
    const calls = serve("get", "/competitions/2/eligible-members", [
      { id: 3, name: "Olu Other", username: null },
    ]);
    const result = await runQuery(() => useEligibleMembers(2));
    expect(calls).toMatchObject([{ method: "GET", path: "/competitions/2/eligible-members" }]);
    expect(result.data).toHaveLength(1);
  });

  it("E10 surfaces a refusal", async () => {
    server.use(
      failEndpoint(
        "get",
        "/competitions/2/eligible-members",
        403,
        "UNAUTHORIZED",
        "Only competition admins can view eligible members",
      ),
    );
    const error = queryError(await runQuery(() => useEligibleMembers(2)));
    expect(error).toMatchObject({
      status: 403,
      code: "UNAUTHORIZED",
      message: "Only competition admins can view eligible members",
    });
  });
});

describe("competition member writes", () => {
  it("E11 POSTs the member and returns the new row with revived dates", async () => {
    const calls = serve("post", "/competitions/2/members", competitionMember());
    const row = await addCompetitionMemberById({
      competition_id: 2,
      member: { user_id: 3, role: "forecaster" },
    });
    expect(calls).toMatchObject([
      {
        method: "POST",
        path: "/competitions/2/members",
        body: { user_id: 3, role: "forecaster" },
      },
    ]);
    expect(row.created_at).toBeInstanceOf(Date);
  });

  it("E11 surfaces 'already a member'", async () => {
    server.use(
      failEndpoint(
        "post",
        "/competitions/2/members",
        400,
        "VALIDATION_ERROR",
        "User is already a member of this competition",
      ),
    );
    const error = await failure(() =>
      addCompetitionMemberById({ competition_id: 2, member: { user_id: 3, role: "admin" } }),
    );
    expect(error.message).toBe("User is already a member of this competition");
  });

  it("E12 DELETEs the membership", async () => {
    const calls = serve("delete", "/competitions/2/members/3");
    await removeCompetitionMember({ competition_id: 2, user_id: 3 });
    expect(calls).toMatchObject([
      { method: "DELETE", path: "/competitions/2/members/3", body: undefined },
    ]);
  });

  it("E13 PATCHes the role", async () => {
    const calls = serve("patch", "/competitions/2/members/3");
    await updateMemberRole({ competition_id: 2, user_id: 3, update: { role: "admin" } });
    expect(calls).toMatchObject([
      { method: "PATCH", path: "/competitions/2/members/3", body: { role: "admin" } },
    ]);
  });

  it("E13 surfaces the last-admin refusal", async () => {
    server.use(
      failEndpoint("patch", "/competitions/2/members/3", 400, "VALIDATION_ERROR", "Cannot demote the last admin"),
    );
    const error = await failure(() =>
      updateMemberRole({ competition_id: 2, user_id: 3, update: { role: "forecaster" } }),
    );
    expect(error).toMatchObject({ status: 400, message: "Cannot demote the last admin" });
  });

  it("invalidate everything under competitions", () => {
    for (const list of [
      addCompetitionMemberByIdInvalidates,
      removeCompetitionMemberInvalidates,
      updateMemberRoleInvalidates,
    ]) {
      expect(list).toContainEqual(keys.competitions.all);
    }
  });
});
