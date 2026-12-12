import { describe, it, expect } from "vitest";

import { resolveButtonLink } from "./announcement";

const base = "https://haruspex.fyi";

describe("resolveButtonLink", () => {
  it("resolves a path against the app's address", () => {
    expect(resolveButtonLink("/props/suggest", base)).toBe(
      "https://haruspex.fyi/props/suggest",
    );
    expect(resolveButtonLink("/props/suggest", `${base}/`)).toBe(
      "https://haruspex.fyi/props/suggest",
    );
  });

  it("keeps a full https URL", () => {
    expect(resolveButtonLink("https://example.com/x?y=1", base)).toBe(
      "https://example.com/x?y=1",
    );
  });

  it("refuses anything that is not a path or an https URL", () => {
    expect(resolveButtonLink("http://example.com", base)).toBeNull();
    expect(resolveButtonLink("javascript:alert(1)", base)).toBeNull();
    expect(resolveButtonLink("//evil.example.com", base)).toBeNull();
    expect(resolveButtonLink("props/suggest", base)).toBeNull();
  });
});
