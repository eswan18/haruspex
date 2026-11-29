/**
 * The real server's `/api/v1` routes, as the Go side lists them:
 * `api/internal/api/testdata/routes.json`, written by
 * `TestRouteListIsCurrent` (api/internal/api/routes_list_test.go), which
 * reads every registration under `api/internal` and `api/cmd` and checks the
 * list against a real mux. `go test ./internal/api` fails when the file is
 * stale, so a route added in Go reaches this list in the same change.
 */
import fs from "node:fs";
import path from "node:path";

import { ROOT } from "../harness";

export const ROUTE_LIST = path.join(ROOT, "api", "internal", "api", "testdata", "routes.json");
export const API_PREFIX = "/api/v1";

export interface RealRoute {
  method: string;
  /** Relative to /api/v1, wildcards as Go writes them: `/props/{prop_id}`. */
  path: string;
  /** "GET /props/{prop_id}": the key of CASES and EXCLUSIONS. */
  key: string;
  /** The Go file that registers it. */
  source: string;
}

export function readRealRoutes(): RealRoute[] {
  const file = JSON.parse(fs.readFileSync(ROUTE_LIST, "utf8")) as {
    routes: { method: string; path: string; source: string }[];
  };
  return file.routes.map((route) => {
    if (!route.path.startsWith(`${API_PREFIX}/`)) {
      throw new Error(`${ROUTE_LIST} lists ${route.path}, which is not under ${API_PREFIX}`);
    }
    const relativePath = route.path.slice(API_PREFIX.length);
    return {
      method: route.method,
      path: relativePath,
      key: `${route.method} ${relativePath}`,
      source: `api/${route.source}`,
    };
  });
}

/**
 * A path pattern with every wildcard written `{}`, so that MSW's
 * `/props/:id` and Go's `/props/{prop_id}` compare equal. A literal segment
 * only matches the same literal: a mock for `/props/with-forecasts` is not
 * the route `/props/{prop_id}`, even though the real server would take
 * "with-forecasts" for a prop id (and refuse it).
 */
export function normalise(pattern: string): string {
  return pattern
    .split("/")
    .map((segment) => (/^:/.test(segment) || /^\{.+\}$/.test(segment) ? "{}" : segment))
    .join("/");
}

/** `*\/api/v1/props/:id` → `/props/:id`; null when it is not an /api/v1 pattern. */
export function mswPathToApiPath(pattern: string): string | null {
  const match = /^(?:\*|https?:\/\/[^/]+)?\/api\/v1(\/.*)$/.exec(pattern);
  return match ? match[1] : null;
}

/** Fills a Go pattern's `{name}` wildcards. */
export function fillGoPattern(pattern: string, params: Record<string, string>): string {
  return pattern.replace(/\{([^}]+)\}/g, (_, name: string) => {
    if (!(name in params)) throw new Error(`no value for the path parameter {${name}} of ${pattern}`);
    return encodeURIComponent(params[name]);
  });
}

/** The names of a Go pattern's wildcards, in order. */
export function goParams(pattern: string): string[] {
  return [...pattern.matchAll(/\{([^}]+)\}/g)].map((m) => m[1]);
}
