import { http, type HttpHandler } from "msw";
import { onTestFinished } from "vitest";

import { apiPath } from "@/mocks/handlers";
import { server } from "@/mocks/server";

/**
 * Every request the page sends during this test, in the order it was sent, as
 * `"GET /competitions/1/scores?exclude_incomplete=false"` (the `/api/v1`
 * prefix dropped). For tests that pin which reads a page makes, how often and
 * in what order. Stops listening when the test ends.
 */
export function recordRequests() {
  const log: string[] = [];
  const listener = ({ request }: { request: Request }) => {
    const url = new URL(request.url);
    const path = url.pathname.replace(/^\/api\/v1/, "");
    log.push(`${request.method} ${path}${url.search}`);
  };
  server.events.on("request:start", listener);
  onTestFinished(() => {
    server.events.removeListener("request:start", listener);
  });
  return {
    log,
    /** How many requests whose path (before any query) is exactly `path`. */
    count(path: string, method = "GET"): number {
      return log.filter((line) => {
        const [m, target] = line.split(" ");
        return m === method && target.split("?")[0] === path;
      }).length;
    },
    /** The paths requested so far (no query, no method), for `toContain`. */
    paths(): string[] {
      return log.map((line) => line.split(" ")[1].split("?")[0]);
    },
  };
}

/**
 * A GET handler that holds every request to `path` until `release()` is
 * called, then lets it through to whichever handler would have answered it.
 * Lets a test see which other reads a page starts while that one is still on
 * its way.
 */
export function holdRequests(path: string): {
  handler: HttpHandler;
  release: () => void;
} {
  let release!: () => void;
  const released = new Promise<void>((resolve) => {
    release = resolve;
  });
  // A test that fails before releasing must not leave a request hanging.
  onTestFinished(() => release());
  // Returning nothing passes the request on to the next matching handler.
  const handler = http.get(apiPath(path), async () => {
    await released;
  });
  return { handler, release };
}
