import { describe, expect, it } from "vitest";

import { suggestedPropList } from "@/mocks/builders";
import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { keys } from "../keys";
import {
  createSuggestedProp,
  createSuggestedPropInvalidates,
  setSuggestedPropStatus,
  setSuggestedPropStatusInvalidates,
  useSuggestedProp,
  useSuggestedProps,
} from "./suggested-props";
import { failure, queryError, renderIdle, runQuery, serve } from "./test-utils";

describe("suggested props", () => {
  it("E36 GETs /suggested-props and revives dates", async () => {
    const calls = serve("get", "/suggested-props", suggestedPropList);
    const result = await runQuery(() => useSuggestedProps());
    expect(calls).toMatchObject([{ method: "GET", path: "/suggested-props", search: "" }]);
    expect(result.data?.[0]?.created_at).toBeInstanceOf(Date);
    expect(result.data?.[0]?.decided_at).toBeNull();
    expect(result.data?.[1]?.decided_at).toBeInstanceOf(Date);
  });

  it("E36 surfaces the refusal", async () => {
    server.use(
      failEndpoint("get", "/suggested-props", 403, "UNAUTHORIZED", "Only admins can view suggested props"),
    );
    const error = queryError(await runQuery(() => useSuggestedProps()));
    expect(error.message).toBe("Only admins can view suggested props");
  });

  it("E37 GETs /suggested-props/{id}, null when there is none, idle without an id", async () => {
    const calls = serve("get", "/suggested-props/2", suggestedPropList[1]);
    const result = await runQuery(() => useSuggestedProp(2));
    expect(calls).toMatchObject([{ method: "GET", path: "/suggested-props/2" }]);
    expect(result.data?.decided_at).toBeInstanceOf(Date);

    serve("get", "/suggested-props/8", null);
    expect((await runQuery(() => useSuggestedProp(8))).data).toBeNull();
    expect(renderIdle(() => useSuggestedProp(undefined)).current.fetchStatus).toBe("idle");
  });

  it("E38 POSTs the suggestion", async () => {
    const calls = serve("post", "/suggested-props");
    await createSuggestedProp({ prop: "The bridge will reopen by June", notes: null });
    expect(calls).toMatchObject([
      {
        method: "POST",
        path: "/suggested-props",
        body: { prop: "The bridge will reopen by June", notes: null },
      },
    ]);
  });

  it("E38 surfaces the field error", async () => {
    server.use(
      failEndpoint("post", "/suggested-props", 400, "VALIDATION_ERROR", "Keep the claim under 500 characters", {
        prop: ["Keep the claim under 500 characters"],
      }),
    );
    const error = await failure(() => createSuggestedProp({ prop: "x".repeat(501) }));
    expect(error.fields).toEqual({ prop: ["Keep the claim under 500 characters"] });
  });

  it("E39 PUTs the status, including null to reopen", async () => {
    const calls = serve("put", "/suggested-props/1/status");
    await setSuggestedPropStatus({ id: 1, update: { status: "accepted" } });
    await setSuggestedPropStatus({ id: 1, update: { status: null } });
    expect(calls.map((c) => [c.method, c.path, c.body])).toEqual([
      ["PUT", "/suggested-props/1/status", { status: "accepted" }],
      ["PUT", "/suggested-props/1/status", { status: null }],
    ]);
  });

  it("invalidate the suggestions and stats", () => {
    for (const list of [createSuggestedPropInvalidates, setSuggestedPropStatusInvalidates]) {
      expect(list).toEqual([keys.suggestedProps.all, keys.stats.all]);
    }
  });
});
