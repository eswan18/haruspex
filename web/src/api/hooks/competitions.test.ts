import { describe, expect, it } from "vitest";

import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";
import { competitionList, competitions } from "@/mocks/fixtures";

import { keys } from "../keys";
import {
  createCompetition,
  createCompetitionInvalidates,
  deleteCompetition,
  deleteCompetitionInvalidates,
  updateCompetition,
  updateCompetitionInvalidates,
  useCompetition,
  useCompetitions,
  useWritableCompetitions,
} from "./competitions";
import { failure, queryError, renderIdle, runQuery, serve } from "./test-utils";

describe("competition reads", () => {
  it("E1 GETs /competitions and revives its dates", async () => {
    const calls = serve("get", "/competitions", competitionList);
    const result = await runQuery(() => useCompetitions());
    expect(calls).toMatchObject([{ method: "GET", path: "/competitions", search: "" }]);
    expect(result.data?.[0]?.created_at).toBeInstanceOf(Date);
    const open = result.data?.find((c) => c.id === competitions.open.id);
    expect(open?.forecasts_close_date).toBeInstanceOf(Date);
    expect(result.data?.find((c) => c.id === competitions.private.id)?.end_date).toBeNull();
  });

  it("E1 stays idle when disabled", () => {
    const result = renderIdle(() => useCompetitions({ enabled: false }));
    expect(result.current.fetchStatus).toBe("idle");
  });

  it("E2 GETs /competitions/writable", async () => {
    const calls = serve("get", "/competitions/writable", [competitions.private]);
    const result = await runQuery(() => useWritableCompetitions());
    expect(calls).toMatchObject([{ method: "GET", path: "/competitions/writable" }]);
    expect(result.data?.[0]?.updated_at).toBeInstanceOf(Date);
  });

  it("E3 GETs /competitions/{id}", async () => {
    const calls = serve("get", "/competitions/1", competitions.open);
    const result = await runQuery(() => useCompetition(1));
    expect(calls).toMatchObject([{ method: "GET", path: "/competitions/1" }]);
    expect(result.data?.forecasts_open_date).toBeInstanceOf(Date);
  });

  it("E3 waits for an id", () => {
    const result = renderIdle(() => useCompetition(undefined));
    expect(result.current.fetchStatus).toBe("idle");
  });

  it("E3 surfaces the envelope as an ApiError", async () => {
    server.use(failEndpoint("get", "/competitions/9", 404, "NOT_FOUND", "Competition not found"));
    const error = queryError(await runQuery(() => useCompetition(9)));
    expect(error).toMatchObject({
      status: 404,
      code: "NOT_FOUND",
      message: "Competition not found",
    });
  });
});

describe("competition writes", () => {
  it("E4 POSTs the body, with a private competition's null dates", async () => {
    const calls = serve("post", "/competitions");
    await createCompetition({
      name: "Office Pool",
      is_private: true,
      forecasts_open_date: null,
      forecasts_close_date: null,
      end_date: null,
    });
    expect(calls).toMatchObject([
      {
        method: "POST",
        path: "/competitions",
        contentType: "application/json",
        body: {
          name: "Office Pool",
          is_private: true,
          forecasts_open_date: null,
          forecasts_close_date: null,
          end_date: null,
        },
      },
    ]);
  });

  it("E4 writes dates as RFC 3339 strings", async () => {
    const calls = serve("post", "/competitions");
    await createCompetition({
      name: "Season",
      forecasts_open_date: new Date("2027-01-01T00:00:00Z"),
      forecasts_close_date: new Date("2027-02-01T00:00:00Z"),
      end_date: new Date("2027-03-01T00:00:00Z"),
    });
    expect(calls[0]?.body).toEqual({
      name: "Season",
      forecasts_open_date: "2027-01-01T00:00:00.000Z",
      forecasts_close_date: "2027-02-01T00:00:00.000Z",
      end_date: "2027-03-01T00:00:00.000Z",
    });
  });

  it("E4 surfaces a validation error", async () => {
    server.use(
      failEndpoint("post", "/competitions", 400, "VALIDATION_ERROR", "Open date must be before close date"),
    );
    const error = await failure(() => createCompetition({ name: "x" }));
    expect(error).toMatchObject({
      status: 400,
      code: "VALIDATION_ERROR",
      message: "Open date must be before close date",
    });
  });

  it("E5 PATCHes /competitions/{id}", async () => {
    const calls = serve("patch", "/competitions/4");
    await updateCompetition({ id: 4, update: { name: "Renamed", end_date: null } });
    expect(calls).toMatchObject([
      { method: "PATCH", path: "/competitions/4", body: { name: "Renamed", end_date: null } },
    ]);
  });

  it("E6 DELETEs /competitions/{id} with a JSON content type and no body", async () => {
    const calls = serve("delete", "/competitions/4");
    await deleteCompetition(4);
    expect(calls).toMatchObject([
      { method: "DELETE", path: "/competitions/4", body: undefined, contentType: "application/json" },
    ]);
  });

  it("E6 surfaces the prop-count refusal", async () => {
    server.use(
      failEndpoint(
        "delete",
        "/competitions/4",
        400,
        "VALIDATION_ERROR",
        "This competition still has 2 props. Delete or move them first.",
      ),
    );
    const error = await failure(() => deleteCompetition(4));
    expect(error.code).toBe("VALIDATION_ERROR");
    expect(error.message).toBe("This competition still has 2 props. Delete or move them first.");
  });

  it("invalidate the competition lists and stats", () => {
    for (const list of [createCompetitionInvalidates, updateCompetitionInvalidates, deleteCompetitionInvalidates]) {
      expect(list).toContainEqual(keys.competitions.all);
      expect(list).toContainEqual(keys.stats.all);
    }
    expect(updateCompetitionInvalidates).toContainEqual(keys.props.all);
  });
});
