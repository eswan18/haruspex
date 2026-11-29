import { describe, expect, it } from "vitest";

import { propList, propWithOptionsFor, props } from "@/mocks/builders";
import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { keys } from "../keys";
import {
  createProp,
  createPropInvalidates,
  deleteProp,
  deletePropInvalidates,
  updateProp,
  updatePropInvalidates,
  useProp,
  useProps,
} from "./props";
import { failure, queryError, renderIdle, runQuery, serve } from "./test-utils";

describe("prop reads", () => {
  it("E14 GETs /props with no filters and revives dates", async () => {
    const calls = serve("get", "/props", propList);
    const result = await runQuery(() => useProps());
    expect(calls).toMatchObject([{ method: "GET", path: "/props", search: "" }]);
    expect(result.data?.[0]?.competition_forecasts_close_date).toBeInstanceOf(Date);
    expect(result.data?.[0]?.competition_forecasts_open_date).toBeInstanceOf(Date);
    expect(result.data?.[0]?.prop_forecasts_due_date).toBeNull();
  });

  it("E14 repeats a filter for several values and sends null literally", async () => {
    const calls = serve("get", "/props", []);
    await runQuery(() => useProps({ competition_id: [3, null], user_id: 2 }));
    expect(calls[0]?.search).toBe("?competition_id=3&competition_id=null&user_id=2");
  });

  it("E14 sends a lone null filter", async () => {
    const calls = serve("get", "/props", []);
    await runQuery(() => useProps({ competition_id: null }));
    expect(calls[0]?.search).toBe("?competition_id=null");
  });

  it("E14 can be held back", () => {
    expect(renderIdle(() => useProps({}, { enabled: false })).current.fetchStatus).toBe("idle");
  });

  it("E15 GETs /props/{id} and revives the prop's dates", async () => {
    const calls = serve("get", "/props/13", propWithOptionsFor(13));
    const result = await runQuery(() => useProp(13));
    expect(calls).toMatchObject([{ method: "GET", path: "/props/13" }]);
    expect(result.data?.options).toHaveLength(3);
    const dated = await (async () => {
      serve("get", "/props/11", propWithOptionsFor(11));
      return runQuery(() => useProp(11));
    })();
    expect(dated.data?.competition_forecasts_close_date).toBeInstanceOf(Date);
  });

  it("E15 passes a JSON null through", async () => {
    serve("get", "/props/99", null);
    const result = await runQuery(() => useProp(99));
    expect(result.data).toBeNull();
    expect(result.isSuccess).toBe(true);
  });

  it("E15 waits for an id", () => {
    expect(renderIdle(() => useProp(undefined)).current.fetchStatus).toBe("idle");
  });

  it("E14 surfaces the envelope", async () => {
    server.use(failEndpoint("get", "/props", 500, "DATABASE_ERROR", "Failed to fetch props"));
    const error = queryError(await runQuery(() => useProps()));
    expect(error).toMatchObject({
      status: 500,
      code: "DATABASE_ERROR",
      message: "Failed to fetch props",
    });
  });
});

describe("prop writes", () => {
  it("E16 POSTs the flat body and returns prop_id", async () => {
    const calls = serve("post", "/props", { prop_id: 55 });
    const created = await createProp({
      text: "Will it rain tomorrow?",
      category_id: 1,
      competition_id: 1,
      notify_members: false,
    });
    expect(created).toEqual({ prop_id: 55 });
    expect(calls).toMatchObject([
      {
        method: "POST",
        path: "/props",
        contentType: "application/json",
        body: {
          text: "Will it rain tomorrow?",
          category_id: 1,
          competition_id: 1,
          notify_members: false,
        },
      },
    ]);
  });

  it("E16 surfaces field errors", async () => {
    server.use(
      failEndpoint("post", "/props", 400, "VALIDATION_ERROR", "Please fix the validation errors", {
        text: ["Proposition text must be at least 8 characters long"],
      }),
    );
    const error = await failure(() => createProp({ text: "short" }));
    expect(error.code).toBe("VALIDATION_ERROR");
    expect(error.message).toBe("Please fix the validation errors");
    expect(error.fields).toEqual({
      text: ["Proposition text must be at least 8 characters long"],
    });
  });

  it("E17 PATCHes /props/{id}", async () => {
    const calls = serve("patch", "/props/11");
    await updateProp({ id: 11, update: { text: "A new, longer text", notes: null } });
    expect(calls).toMatchObject([
      { method: "PATCH", path: "/props/11", body: { text: "A new, longer text", notes: null } },
    ]);
  });

  it("E18 DELETEs /props/{id}", async () => {
    const calls = serve("delete", "/props/11");
    await deleteProp(11);
    expect(calls).toMatchObject([{ method: "DELETE", path: "/props/11", body: undefined }]);
  });

  it("E18 says so when the session has ended", async () => {
    server.use(
      failEndpoint("delete", "/props/11", 401, "UNAUTHORIZED", "Anything the server says"),
    );
    const error = await failure(() => deleteProp(11));
    expect(error.status).toBe(401);
    expect(error.message).toBe("You've been signed out. Sign in again to send this.");
  });

  it("invalidate props, forecasts' prop columns, competitions and stats", () => {
    for (const list of [createPropInvalidates, updatePropInvalidates, deletePropInvalidates]) {
      expect(list).toContainEqual(keys.props.all);
      expect(list).toContainEqual(keys.competitions.all);
      expect(list).toContainEqual(keys.stats.all);
    }
    expect(updatePropInvalidates).toContainEqual(keys.forecasts.all);
    expect(deletePropInvalidates).toContainEqual(keys.forecasts.all);
    expect(props.open.prop_id).toBe(11);
  });
});
