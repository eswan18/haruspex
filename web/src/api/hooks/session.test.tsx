import type { ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { http } from "msw";
import { describe, expect, it } from "vitest";

import { anonymous, config, meFor, users } from "@/mocks/fixtures";
import { apiPath, failEndpoint, noContent } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import {
  useConfig,
  useLogoutMutation,
  useMe,
  useStartImpersonation,
  useStopImpersonation,
  useUnsubscribePreview,
} from "./session";
import { queryError, renderIdle, runQuery, serve } from "./test-utils";

function clientWrapper() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
}

describe("session reads", () => {
  it("E51 GETs /me and revives the user's dates", async () => {
    const calls = serve("get", "/me", meFor(users.admin, true));
    const { result } = renderHook(() => useMe(), { wrapper: clientWrapper() });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(calls).toMatchObject([{ method: "GET", path: "/me", search: "" }]);
    expect(result.current.user?.created_at).toBeInstanceOf(Date);
    expect(result.current.impersonating).toBe(true);
  });

  it("E51 reports an anonymous caller as user null", async () => {
    serve("get", "/me", anonymous);
    const { result } = renderHook(() => useMe(), { wrapper: clientWrapper() });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(result.current.user).toBeNull();
  });

  it("E55 GETs /config", async () => {
    const calls = serve("get", "/config", config);
    const { result } = renderHook(() => useConfig(), {
      wrapper: clientWrapper(),
    });
    await waitFor(() => expect(result.current.isLoading).toBe(false));
    expect(calls).toMatchObject([{ method: "GET", path: "/config" }]);
    expect(result.current.config).toEqual(config);
  });

  it("E56 GETs /unsubscribe-preview with the token as t", async () => {
    const calls = serve("get", "/unsubscribe-preview", {
      type: "competition.prop_added",
    });
    const result = await runQuery(() =>
      useUnsubscribePreview("2:competition.prop_added:abc="),
    );
    expect(calls).toMatchObject([
      {
        method: "GET",
        path: "/unsubscribe-preview",
        search: "?t=2%3Acompetition.prop_added%3Aabc%3D",
      },
    ]);
    expect(result.data).toEqual({ type: "competition.prop_added" });
  });

  it("E56 surfaces an invalid link", async () => {
    server.use(
      failEndpoint(
        "get",
        "/unsubscribe-preview",
        400,
        "VALIDATION_ERROR",
        "This unsubscribe link is not valid.",
      ),
    );
    const error = queryError(
      await runQuery(() => useUnsubscribePreview("junk")),
    );
    expect(error).toMatchObject({
      status: 400,
      code: "VALIDATION_ERROR",
      message: "This unsubscribe link is not valid.",
    });
  });

  it("E56 waits for a token", () => {
    expect(
      renderIdle(() => useUnsubscribePreview(undefined)).current.fetchStatus,
    ).toBe("idle");
  });
});

describe("session writes", () => {
  it("E54 POSTs /logout", async () => {
    const calls = serve("post", "/logout");
    serve("get", "/me", anonymous);
    const { result } = renderHook(() => useLogoutMutation(), {
      wrapper: clientWrapper(),
    });
    await result.current.mutateAsync();
    expect(calls).toMatchObject([
      {
        method: "POST",
        path: "/logout",
        body: undefined,
        contentType: "application/json",
      },
    ]);
  });

  it("E54 cancels in-flight reads before it POSTs /logout", async () => {
    // A read answering after sign-out could carry cookies from a token
    // refresh and sign the reader back in (DECISIONS.md, 36).
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    let readSignal: AbortSignal | undefined;
    void client
      .fetchQuery({
        queryKey: ["slow-read"],
        queryFn: ({ signal }) => {
          readSignal = signal;
          return new Promise((_, reject) =>
            signal.addEventListener("abort", () => reject(signal.reason)),
          );
        },
      })
      .catch(() => {});
    let abortedAtPost: boolean | undefined;
    server.use(
      http.post(apiPath("/logout"), () => {
        abortedAtPost = readSignal?.aborted;
        return noContent();
      }),
    );
    serve("get", "/me", anonymous);
    const { result } = renderHook(() => useLogoutMutation(), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    });
    await result.current.mutateAsync();
    expect(abortedAtPost).toBe(true);
  });

  it("E52 POSTs { user_id } to /impersonation", async () => {
    const calls = serve("post", "/impersonation");
    serve("get", "/me", meFor(users.other, true));
    const { result } = renderHook(() => useStartImpersonation(), {
      wrapper: clientWrapper(),
    });
    await result.current.mutateAsync({ user_id: 3 });
    expect(calls).toMatchObject([
      { method: "POST", path: "/impersonation", body: { user_id: 3 } },
    ]);
  });

  it("E52 surfaces a refusal as an ApiError", async () => {
    server.use(
      failEndpoint(
        "post",
        "/impersonation",
        400,
        "VALIDATION_ERROR",
        "Cannot impersonate another admin",
      ),
    );
    const { result } = renderHook(() => useStartImpersonation(), {
      wrapper: clientWrapper(),
    });
    await expect(
      result.current.mutateAsync({ user_id: 1 }),
    ).rejects.toMatchObject({
      name: "ApiError",
      status: 400,
      code: "VALIDATION_ERROR",
      message: "Cannot impersonate another admin",
    });
  });

  it("E53 DELETEs /impersonation", async () => {
    const calls = serve("delete", "/impersonation");
    serve("get", "/me", anonymous);
    const { result } = renderHook(() => useStopImpersonation(), {
      wrapper: clientWrapper(),
    });
    await result.current.mutateAsync();
    expect(calls).toMatchObject([
      { method: "DELETE", path: "/impersonation", body: undefined },
    ]);
  });
});
