import { describe, expect, it } from "vitest";

import { categoryList } from "@/mocks/builders";
import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { useCategories } from "./categories";
import { queryError, renderIdle, runQuery, serve } from "./test-utils";

describe("categories", () => {
  it("E30 GETs /categories and revives dates", async () => {
    const calls = serve("get", "/categories", categoryList);
    const result = await runQuery(() => useCategories());
    expect(calls).toMatchObject([{ method: "GET", path: "/categories", search: "" }]);
    expect(result.data).toHaveLength(2);
    expect(result.data?.[0]?.created_at).toBeInstanceOf(Date);
    expect(result.data?.[0]?.updated_at).toBeInstanceOf(Date);
  });

  it("E30 can be held back", () => {
    expect(renderIdle(() => useCategories({ enabled: false })).current.fetchStatus).toBe("idle");
  });

  it("E30 surfaces a 401 as an ApiError", async () => {
    server.use(
      failEndpoint("get", "/categories", 401, "UNAUTHORIZED", "You must be logged in to view categories"),
    );
    const error = queryError(await runQuery(() => useCategories()));
    expect(error).toMatchObject({
      status: 401,
      code: "UNAUTHORIZED",
      message: "You must be logged in to view categories",
    });
  });
});
