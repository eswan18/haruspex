import { describe, expect, it } from "vitest";

import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { keys } from "../keys";
import {
  deleteResolution,
  deleteResolutionInvalidates,
  resolveProp,
  resolvePropInvalidates,
  unresolveProp,
  unresolvePropInvalidates,
} from "./resolutions";
import { failure, serve } from "./test-utils";

describe("resolutions", () => {
  it("E27 PUTs a binary resolution", async () => {
    const calls = serve("put", "/props/11/resolution");
    await resolveProp({ prop_id: 11, request: { resolution: true, notes: "Confirmed" } });
    expect(calls).toMatchObject([
      {
        method: "PUT",
        path: "/props/11/resolution",
        contentType: "application/json",
        body: { resolution: true, notes: "Confirmed" },
      },
    ]);
  });

  it("E27 PUTs choice outcomes and a void", async () => {
    const calls = serve("put", "/props/13/resolution");
    await resolveProp({
      prop_id: 13,
      request: {
        outcomes: [
          { option_id: 101, outcome: true },
          { option_id: 102, outcome: false },
        ],
        overwrite: true,
      },
    });
    await resolveProp({ prop_id: 13, request: { voided: true } });
    expect(calls.map((c) => c.body)).toEqual([
      {
        outcomes: [
          { option_id: 101, outcome: true },
          { option_id: 102, outcome: false },
        ],
        overwrite: true,
      },
      { voided: true },
    ]);
  });

  it("E27 surfaces 'already has a resolution'", async () => {
    server.use(
      failEndpoint("put", "/props/12/resolution", 400, "VALIDATION_ERROR", "Proposition 12 already has a resolution"),
    );
    const error = await failure(() => resolveProp({ prop_id: 12, request: { resolution: false } }));
    expect(error).toMatchObject({
      code: "VALIDATION_ERROR",
      message: "Proposition 12 already has a resolution",
    });
  });

  it("E28 DELETEs /props/{id}/resolution", async () => {
    const calls = serve("delete", "/props/12/resolution");
    await unresolveProp(12);
    expect(calls).toMatchObject([
      { method: "DELETE", path: "/props/12/resolution", body: undefined },
    ]);
  });

  it("E28 surfaces a refusal", async () => {
    server.use(
      failEndpoint(
        "delete",
        "/props/12/resolution",
        403,
        "UNAUTHORIZED",
        "Only the prop's owner, a competition admin or a site admin can unresolve it",
      ),
    );
    const error = await failure(() => unresolveProp(12));
    expect(error.status).toBe(403);
    expect(error.code).toBe("UNAUTHORIZED");
  });

  it("E29 DELETEs /resolutions/{id}", async () => {
    const calls = serve("delete", "/resolutions/31");
    await deleteResolution(31);
    expect(calls).toMatchObject([{ method: "DELETE", path: "/resolutions/31", body: undefined }]);
  });

  it("all three invalidate props, forecasts and competitions", () => {
    for (const list of [
      resolvePropInvalidates,
      unresolvePropInvalidates,
      deleteResolutionInvalidates,
    ]) {
      expect(list).toEqual([keys.props.all, keys.forecasts.all, keys.competitions.all]);
    }
  });
});
