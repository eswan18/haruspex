import { describe, expect, it } from "vitest";

import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { keys } from "../keys";
import { updatePropOptions, updatePropOptionsInvalidates } from "./prop-options";
import { failure, serve } from "./test-utils";

describe("prop options", () => {
  it("E19 PUTs the labels to /props/{id}/options", async () => {
    const calls = serve("put", "/props/13/options");
    await updatePropOptions({
      prop_id: 13,
      update: {
        options: [
          { id: 101, text: "Crimson" },
          { id: 102, text: "Green" },
        ],
      },
    });
    expect(calls).toMatchObject([
      {
        method: "PUT",
        path: "/props/13/options",
        contentType: "application/json",
        body: {
          options: [
            { id: 101, text: "Crimson" },
            { id: 102, text: "Green" },
          ],
        },
      },
    ]);
  });

  it("E19 surfaces field errors", async () => {
    server.use(
      failEndpoint("put", "/props/13/options", 400, "VALIDATION_ERROR", "Please fix the validation errors", {
        options: ["Options must be unique"],
      }),
    );
    const error = await failure(() => updatePropOptions({ prop_id: 13, update: { options: [] } }));
    expect(error.fields).toEqual({ options: ["Options must be unique"] });
  });

  it("invalidates props, forecasts and competitions (scores)", () => {
    expect(updatePropOptionsInvalidates).toEqual([
      keys.props.all,
      keys.forecasts.all,
      keys.competitions.all,
    ]);
  });
});
