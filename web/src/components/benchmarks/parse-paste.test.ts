import { describe, expect, it } from "vitest";
import { parseBenchmarkPaste } from "./parse-paste";

const props = [
  { prop_id: 1, prop_kind: "binary" as const, options: [] },
  {
    prop_id: 2,
    prop_kind: "one_of" as const,
    options: [11, 12].map((id, position) => ({
      option_id: id,
      position,
      text: String(id),
      outcome: null,
      user_forecast: null,
      community_average: null,
    })),
  },
];

describe("benchmark TSV", () => {
  it("keeps physical line numbers and diagnoses invalid fields and conflicts", () => {
    const result = parseBenchmarkPaste(
      [
        "1\t0\t0",
        "",
        "1\t\t60",
        "2\t88\t50",
        "2\t11\t101",
        "1\t0\t1",
        "2\t11\t60\tnote",
        "2\t12\t40\tother note",
        "prop\t0\t50",
        "1\t0\t\tnote",
      ].join("\r\n"),
      props,
    );
    expect(result.issues).toEqual([
      expect.stringContaining('Line 3: Invalid option ID ""'),
      expect.stringContaining("Expected 11, 12"),
      expect.stringContaining("Line 5: Enter a percentage"),
      expect.stringContaining("Line 6: Duplicate of line 1"),
      expect.stringContaining("Line 8: Conflicting notes for prop #2"),
      expect.stringContaining("Line 9: Enter a numeric prop ID"),
      expect.stringContaining("Line 10: Enter a percentage"),
    ]);
  });

  it("ignores blank template values and counts only supplied forecasts", () => {
    const result = parseBenchmarkPaste(
      "1\t0\t\t\n2\t11\t0\tnote\n2\t12\t100",
      props,
    );
    expect(result.issues).toEqual([]);
    expect(result.missing).toEqual([1]);
    expect(result.count).toBe(2);
    expect(result.entries.get(2)).toEqual({
      values: { 11: "0", 12: "100" },
      notes: "note",
    });
    expect(parseBenchmarkPaste("1\t0\t\t", props).issues).toContainEqual(
      expect.stringContaining("no forecasts"),
    );
  });
});
