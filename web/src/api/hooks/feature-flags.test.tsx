import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { featureFlagList } from "@/mocks/builders";
import { anonymous, meFor, users } from "@/mocks/fixtures";
import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { keys } from "../keys";
import { useMe } from "./session";
import {
  createFeatureFlag,
  createFeatureFlagInvalidates,
  updateFeatureFlag,
  updateFeatureFlagInvalidates,
  useFeatureFlag,
  useFeatureFlags,
} from "./feature-flags";
import { failure, queryError, runQuery, serve } from "./test-utils";

function clientWrapper() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
}

describe("feature flags", () => {
  it("E40 GETs the caller's flag once /me names a user", async () => {
    serve("get", "/me", meFor(users.member));
    const calls = serve("get", "/me/feature-flags/personal-props", { enabled: true });
    const { result } = renderHook(() => useFeatureFlag("personal-props"), {
      wrapper: clientWrapper(),
    });
    await waitFor(() => expect(result.current.enabled).toBe(true));
    expect(calls).toMatchObject([
      { method: "GET", path: "/me/feature-flags/personal-props", search: "" },
    ]);
  });

  it("E40 is off, and asks nothing, for an anonymous reader", async () => {
    serve("get", "/me", anonymous);
    const { result } = renderHook(
      () => ({ flag: useFeatureFlag("personal-props"), me: useMe() }),
      { wrapper: clientWrapper() },
    );
    await waitFor(() => expect(result.current.me.isLoading).toBe(false));
    expect(result.current.flag.enabled).toBe(false);
  });

  it("E40 is off on any failure", async () => {
    serve("get", "/me", meFor(users.member));
    server.use(failEndpoint("get", "/me/feature-flags/personal-props", 500, "DATABASE_ERROR", "Failed to check feature flag"));
    const { result } = renderHook(() => useFeatureFlag("personal-props"), {
      wrapper: clientWrapper(),
    });
    await waitFor(() => expect(result.current.error).not.toBeNull());
    expect(result.current.enabled).toBe(false);
  });

  it("E41 GETs /feature-flags", async () => {
    const calls = serve("get", "/feature-flags", featureFlagList);
    const result = await runQuery(() => useFeatureFlags());
    expect(calls).toMatchObject([{ method: "GET", path: "/feature-flags", search: "" }]);
    expect(result.data).toHaveLength(2);
    expect(result.data?.[1]?.user_id).toBe(2);
  });

  it("E41 surfaces the refusal", async () => {
    server.use(
      failEndpoint("get", "/feature-flags", 403, "UNAUTHORIZED", "Only admins can get all feature flags"),
    );
    const error = queryError(await runQuery(() => useFeatureFlags()));
    expect(error).toMatchObject({ status: 403, message: "Only admins can get all feature flags" });
  });

  it("E42 POSTs the flag and returns its id", async () => {
    const calls = serve("post", "/feature-flags", { id: 9 });
    const result = await createFeatureFlag({ name: "personal-props", user_id: null, enabled: true });
    expect(result).toEqual({ id: 9 });
    expect(calls).toMatchObject([
      {
        method: "POST",
        path: "/feature-flags",
        body: { name: "personal-props", user_id: null, enabled: true },
      },
    ]);
  });

  it("E42 surfaces a duplicate as a database error", async () => {
    server.use(
      failEndpoint("post", "/feature-flags", 500, "DATABASE_ERROR", "Failed to create feature flag"),
    );
    const error = await failure(() => createFeatureFlag({ name: "x", enabled: true }));
    expect(error).toMatchObject({ code: "DATABASE_ERROR", message: "Failed to create feature flag" });
  });

  it("E43 PATCHes /feature-flags/{id}", async () => {
    const calls = serve("patch", "/feature-flags/2");
    await updateFeatureFlag({ id: 2, update: { enabled: false } });
    expect(calls).toMatchObject([
      { method: "PATCH", path: "/feature-flags/2", body: { enabled: false } },
    ]);
  });

  it("invalidate every flag read", () => {
    expect(createFeatureFlagInvalidates).toEqual([keys.featureFlags.all]);
    expect(updateFeatureFlagInvalidates).toEqual([keys.featureFlags.all]);
  });
});
