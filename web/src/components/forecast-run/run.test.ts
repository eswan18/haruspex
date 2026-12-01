import { describe, expect, it } from "vitest";

import { choiceLabel, receipt } from "./run";

describe("how the run prints a choice forecast", () => {
  it("prints a figure per option while they fit on a row", () => {
    expect(choiceLabel({ 1: 0.5, 2: 0.3, 3: 0.2 }, [1, 2, 3])).toBe("50 / 30 / 20");
  });

  it("counts the options instead once there are too many to fit", () => {
    const ids = Array.from({ length: 15 }, (_, k) => k + 1);
    const values = Object.fromEntries(ids.map((id) => [id, 0]));
    expect(choiceLabel(values, ids)).toBe("15 options");
  });

  it("leaves the count out of the line under the card", () => {
    expect(receipt("03", "62%")).toBe("✓ 03 recorded at 62%");
    expect(receipt("11", "15 options")).toBe("✓ 11 recorded");
  });
});
