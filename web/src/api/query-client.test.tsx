import type { ReactNode } from "react";
import { QueryClientProvider, type QueryClient } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";

import type { NotificationPreferences, VUser } from "@/api/types.gen";
import { competitionList, meFor, users } from "@/mocks/fixtures";
import { apiError, apiPath, noContent } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { useCompetitions } from "./hooks/competitions";
import { useFeatureFlag } from "./hooks/feature-flags";
import {
  useLogoutMutation,
  useMe,
  useStartImpersonation,
} from "./hooks/session";
import { keys } from "./keys";
import { createQueryClient } from "./query-client";

/**
 * A server with one session cookie: `/me`, the reader's flags and E1 answer
 * for whoever it currently names, a flag asked for with no session is 401 as
 * the real server's is, and sign-out and impersonation change who it names.
 */
function serveSession(options: {
  reader: VUser;
  flagOn: (reader: VUser) => boolean;
  impersonate?: VUser;
}) {
  let reader: VUser | null = options.reader;
  server.use(
    http.get(apiPath("/me"), () =>
      HttpResponse.json(meFor(reader, reader === options.impersonate)),
    ),
    http.get(apiPath("/me/feature-flags/:name"), () =>
      reader === null
        ? apiError(401, "UNAUTHORIZED", "Unauthorized")
        : HttpResponse.json({ enabled: options.flagOn(reader) }),
    ),
    http.get(apiPath("/competitions"), () =>
      HttpResponse.json(
        competitionList.filter(
          (competition) => reader?.is_admin || !competition.is_private,
        ),
      ),
    ),
    http.post(apiPath("/logout"), () => {
      reader = null;
      return noContent();
    }),
    http.post(apiPath("/impersonation"), () => {
      reader = options.impersonate ?? null;
      return noContent();
    }),
  );
}

/** Every request the page sends from here on, as "METHOD /path" under /api/v1. */
function recordRequests() {
  const fetchSpy = vi.spyOn(globalThis, "fetch");
  return () =>
    fetchSpy.mock.calls.map(([url, init]) => {
      const path = new URL(String(url)).pathname.replace(/^\/api\/v1/, "");
      return `${init?.method ?? "GET"} ${path}`;
    });
}

function withClient(client: QueryClient) {
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
}

/** Lets whatever the last session change set off finish. */
async function settle(client: QueryClient) {
  await waitFor(() => expect(client.isFetching()).toBe(0));
}

describe("resetSession", () => {
  it("signing out sends nothing that needs a session, though the reader's flag is on screen (F2)", async () => {
    serveSession({ reader: users.member, flagOn: () => true });
    const client = createQueryClient();
    // Something cached for the reader but not on screen.
    client.setQueryData<NotificationPreferences>(keys.notificationPreferences.mine(), {
      "competition.member_added": true,
      "competition.prop_added": false,
      "admin.announcement": true,
    });
    const { result } = renderHook(
      () => ({
        me: useMe(),
        flag: useFeatureFlag("personal-props"),
        logout: useLogoutMutation(),
      }),
      { wrapper: withClient(client) },
    );
    await waitFor(() => expect(result.current.flag.enabled).toBe(true));

    const sent = recordRequests();
    await act(() => result.current.logout.mutateAsync());
    await waitFor(() => expect(result.current.me.user).toBeNull());
    await settle(client);

    // The flag is asked for only while there is a reader to ask about.
    expect(sent()).toEqual(["POST /logout", "GET /me"]);
    expect(result.current.flag).toMatchObject({ enabled: false, error: null });
    // Nothing fetched for the old reader is kept.
    expect(client.getQueryData(keys.featureFlags.mine("personal-props"))).toBeUndefined();
    expect(client.getQueryData(keys.notificationPreferences.mine())).toBeUndefined();
  });

  it("a change of reader refetches what is on screen as the new reader, showing nothing of the old one", async () => {
    serveSession({
      reader: users.admin,
      flagOn: (reader) => reader.is_admin,
      impersonate: users.member,
    });
    const client = createQueryClient();
    // Every render's view of who the reader is and what was fetched for them.
    const renders: { reader?: number; flag: boolean; competitions?: number }[] = [];
    const { result } = renderHook(
      () => {
        const me = useMe();
        const flag = useFeatureFlag("personal-props");
        const competitions = useCompetitions({ enabled: Boolean(me.user) });
        renders.push({
          reader: me.user?.id,
          flag: flag.enabled,
          competitions: competitions.data?.length,
        });
        return { me, flag, competitions, impersonate: useStartImpersonation() };
      },
      { wrapper: withClient(client) },
    );
    await waitFor(() => {
      expect(result.current.flag.enabled).toBe(true);
      expect(result.current.competitions.data).toHaveLength(3);
    });

    const sent = recordRequests();
    const before = renders.length;
    await act(() => result.current.impersonate.mutateAsync({ user_id: users.member.id }));
    await waitFor(() => {
      expect(result.current.me.user?.id).toBe(users.member.id);
      expect(result.current.competitions.data).toHaveLength(2);
    });
    await settle(client);

    expect(result.current.flag).toMatchObject({ enabled: false, error: null });
    expect(sent().sort()).toEqual(
      [
        "POST /impersonation",
        "GET /me",
        "GET /me/feature-flags/personal-props",
        "GET /competitions",
      ].sort(),
    );
    // Once the new reader is known, no render shows the old reader's answers.
    const asNewReader = renders
      .slice(before)
      .filter((render) => render.reader === users.member.id);
    expect(asNewReader.length).toBeGreaterThan(0);
    expect(asNewReader.filter((render) => render.flag)).toEqual([]);
    expect(asNewReader.filter((render) => render.competitions === 3)).toEqual([]);
  });
});
