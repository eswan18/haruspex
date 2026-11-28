import "@testing-library/jest-dom/vitest";

import { cleanup } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, expect, vi } from "vitest";

import { toast } from "@/hooks/use-toast";
import { server } from "@/mocks/server";

// jsdom leaves these out; next-themes, Radix and the router's scroll
// restoration call them.
if (!window.matchMedia) {
  window.matchMedia = (query: string) =>
    ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: () => {},
      removeEventListener: () => {},
      addListener: () => {},
      removeListener: () => {},
      dispatchEvent: () => false,
    }) as MediaQueryList;
}
window.scrollTo = (() => {}) as typeof window.scrollTo;
if (!("ResizeObserver" in globalThis)) {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
}
if (!Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = () => {};
}
if (!Element.prototype.hasPointerCapture) {
  Element.prototype.hasPointerCapture = () => false;
  Element.prototype.releasePointerCapture = () => {};
}

// A request no handler answers is a test failure, not a console line: the
// client would otherwise turn it into an ordinary "couldn't reach Haruspex"
// and a page calling an endpoint nobody mocked would pass unnoticed.
const unhandled: string[] = [];
beforeAll(() =>
  server.listen({
    async onUnhandledFrame({ frame, defaults }) {
      unhandled.push((await frame.getUnhandledMessage()).trim());
      defaults.error();
    },
  }),
);

afterEach(() => {
  const missed = unhandled.splice(0);
  expect(missed, "requests with no mock handler").toEqual([]);
});

afterEach(() => {
  cleanup();
  server.resetHandlers();
  // The toast store is module-level and holds one toast: without this the
  // last test's toast would still be showing in the next test's Toaster.
  toast({}).dismiss();
  window.localStorage.clear();
  vi.restoreAllMocks();
});

afterAll(() => server.close());
