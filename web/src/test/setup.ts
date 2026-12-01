import "@testing-library/jest-dom/vitest";

import { cleanup, configure } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, expect, vi } from "vitest";

import { toast } from "@/hooks/use-toast";
import { server } from "@/mocks/server";

// How long findBy… and waitFor wait: 5 s, not Testing Library's 1 s.
//
// The first findBy after rendering a page in a fresh test file waits for
// real start-up work: the page is a lazy route, so its module graph is
// transformed (by the one Vite process every worker shares) and evaluated
// right then, and its first render runs cold. For the form pages (the two
// new-prop pages, admin competitions) that is ~0.6 s on an idle machine
// with one file, ~1 s at the default 9 workers on 10 cores, and ~2.3 s when
// the machine is busy, so at 1 s those tests failed whenever anything else
// was running. It is not MSW start-up (a warm-up request changes nothing),
// not the role queries (16 ms), not the date pickers (closed at that point)
// and not fake timers (pinNow fakes Date only). Capping workers was measured
// too: 5 workers only brings the worst case to ~0.8 s, still close to 1 s,
// for a 30% longer run. A findBy returns as soon as its element appears, so
// passing tests are no slower; only a query that genuinely fails takes longer
// to say so. vite.config.ts's testTimeout stays well above this, so such a
// failure reports the query, not a test timeout.
configure({ asyncUtilTimeout: 5_000 });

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
  // The dashboard remembers a put-away "forecasts open" notice here.
  window.sessionStorage.clear();
  vi.restoreAllMocks();
});

afterAll(() => server.close());
