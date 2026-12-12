import { describe, expect, it } from "vitest";
import { validateOptionLabels } from "./choice-forecast";

describe("validateOptionLabels", () => {
  it("accepts 2..20 trimmed unique non-empty labels", () => {
    expect(validateOptionLabels(["Knicks", " Spurs "])).toEqual([]);
  });
  it("rejects fewer than 2", () => {
    expect(validateOptionLabels(["Only"])).not.toEqual([]);
  });
  it("rejects more than 20", () => {
    const many = Array.from({ length: 21 }, (_, i) => `Option ${i}`);
    expect(validateOptionLabels(many)).not.toEqual([]);
  });
  it("rejects blank labels", () => {
    expect(validateOptionLabels(["A", "   "])).not.toEqual([]);
  });
  it("rejects duplicates after trimming", () => {
    expect(validateOptionLabels(["A", "A "])).not.toEqual([]);
  });
  it("rejects labels over 200 characters", () => {
    expect(validateOptionLabels(["A", "x".repeat(201)])).not.toEqual([]);
  });
});
