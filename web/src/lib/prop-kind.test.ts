import { describe, expect, it } from "vitest";
import { PROP_KINDS, PROP_KIND_LABELS, isChoiceKind } from "./prop-kind";

describe("prop-kind", () => {
  it("lists exactly the three kinds with a label each", () => {
    expect([...PROP_KINDS]).toEqual(["binary", "one_of", "any_of"]);
    for (const kind of PROP_KINDS) {
      expect(PROP_KIND_LABELS[kind]).toBeTruthy();
    }
  });

  it("isChoiceKind is true for one_of and any_of only", () => {
    expect(isChoiceKind("binary")).toBe(false);
    expect(isChoiceKind("one_of")).toBe(true);
    expect(isChoiceKind("any_of")).toBe(true);
  });
});
