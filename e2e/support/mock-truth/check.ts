/**
 * The machinery of the mock-truth check (e2e/mock-truth.e2e.ts): making one
 * request of the real server and of the mock handlers, comparing the two
 * answers, and writing a report a person (or an agent reading only the CI
 * log) can act on. The spec itself holds only the cases and the exclusions.
 */
import { request as playwrightRequest } from "@playwright/test";

import { APP_URL, STATE, type SessionUser } from "../harness";
import type { Declarations } from "./declared";
import type { Mocks, TaggedHandler } from "./mocks";
import {
  API_PREFIX,
  fillGoPattern,
  goParams,
  mswPathToApiPath,
  normalise,
  type RealRoute,
} from "./routes";
import {
  compareShapes,
  preview,
  shapeOf,
  type Finding,
  type GapCandidate,
} from "./shape";

// --- cases -------------------------------------------------------------------

/**
 * A value that differs between the two worlds: the real server's seeded ids
 * are not the mocks' fixture ids, so "the competition the reader is in" is
 * id 57 on one side and id 2 on the other. Anywhere a case gives a value,
 * `split(real, mock)` may stand in for it, nested inside a body too.
 */
export class Split<T> {
  constructor(
    readonly real: T,
    readonly mock: T,
  ) {}
}
export const split = <T>(real: T, mock: T) => new Split(real, mock);

type Side = "real" | "mock";

function resolveSide(value: unknown, side: Side): unknown {
  if (value instanceof Split) return resolveSide(value[side], side);
  if (Array.isArray(value)) return value.map((item) => resolveSide(item, side));
  if (value && typeof value === "object" && !(value instanceof Date)) {
    return Object.fromEntries(
      Object.entries(value).map(([key, item]) => [key, resolveSide(item, side)]),
    );
  }
  return value;
}

type Scalar = string | number;

/** One request, made of the real server and of every mock handler for its route. */
export interface Case {
  /** What it asks, for the log: "a choice prop the caller forecast". */
  name: string;
  /** The seeded session the real request carries, or none. */
  as: SessionUser | "anonymous";
  /** Path parameters, by the names the Go pattern gives them. */
  params?: Record<string, Scalar | Split<Scalar>>;
  query?: Record<string, Scalar | Split<Scalar>>;
  /** The JSON body (non-GET only); absent, the request has none. */
  body?: unknown;
  /**
   * The mock handlers that answer, when the default ones do not model this
   * request: e.g. `m.call("sessionHandlers", { user: null })` for a
   * signed-out caller. Only the handlers for this route are used. Absent:
   * every handler any factory makes for this route, called with defaults.
   */
  world?: (mocks: Mocks) => TaggedHandler[];
  /**
   * Values that must be equal, where the shape alone would let the mock say
   * something the server does not: a projection of each side's body. It must
   * not depend on the two worlds' ids.
   */
  same?: { what: string; of: (body: never) => unknown };
  /**
   * Run after the real request, to undo a side effect another spec would
   * see (only ever on a row this check's own request created).
   */
  after?: () => Promise<void>;
}

/**
 * A deliberate exception, each with the reason. `route` is the key of the
 * route ("GET /props/{prop_id}").
 *
 * - "no mock": a real route the mocks are not meant to answer.
 * - "response": the request is still made (so a missing route still fails),
 *   but the answers are not compared.
 * - "path": one position in the body, and everything under it, is not
 *   compared (a finding about the real server, or a gap that cannot be
 *   filled). `path` is written as the report writes it (`$[].options`).
 */
export type Exclusion =
  | { route: string; what: "no mock"; why: string }
  | { route: string; what: "response"; why: string }
  | { route: string; what: "path"; path: string; why: string };

// --- answers -----------------------------------------------------------------

export type Body =
  | { kind: "none" }
  | { kind: "json"; value: unknown }
  | { kind: "text"; text: string };

export interface Answer {
  status: number;
  body: Body;
  allow?: string;
}

function parseBody(text: string): Body {
  if (text === "") return { kind: "none" };
  try {
    return { kind: "json", value: JSON.parse(text) as unknown };
  } catch {
    return { kind: "text", text };
  }
}

function showBody(body: Body): string {
  if (body.kind === "none") return "no body";
  if (body.kind === "text") return `a body that is not JSON: ${preview(body.text, 200)}`;
  return preview(body.value, 300);
}

/**
 * Why this answer came from the router rather than a handler: "no such
 * route" (404 `Not found`) or "no such method" (405), per API.md §1.4. A
 * handler's own NOT_FOUND always has a message of its own.
 */
export function routerRefusal(answer: Answer): string | null {
  if (answer.status === 405) {
    return `405 Method not allowed from the router${answer.allow ? ` (Allow: ${answer.allow})` : ""}`;
  }
  if (answer.status === 404 && answer.body.kind === "json") {
    const error = (answer.body.value as { error?: { code?: string; message?: string } } | null)?.error;
    if (error?.code === "NOT_FOUND" && error.message === "Not found") {
      return "404 Not found from the router (no route has this path)";
    }
  }
  return null;
}

export interface Prepared {
  method: string;
  /** The path and query on each side, from /api/v1 on. */
  realUrl: string;
  mockUrl: string;
  realBody?: string;
  mockBody?: string;
  as: Case["as"];
}

function urlFor(route: RealRoute, kase: Case, side: Side): string {
  const params: Record<string, string> = {};
  for (const name of goParams(route.path)) {
    const value = kase.params?.[name];
    if (value === undefined) {
      throw new Error(`case "${kase.name}" of ${route.key} gives no value for {${name}}`);
    }
    params[name] = String(resolveSide(value, side));
  }
  let url = API_PREFIX + fillGoPattern(route.path, params);
  if (kase.query) {
    const query = new URLSearchParams();
    for (const [name, value] of Object.entries(kase.query)) {
      query.append(name, String(resolveSide(value, side)));
    }
    url += `?${query}`;
  }
  return url;
}

export function prepare(route: RealRoute, kase: Case): Prepared {
  const body = (side: Side) =>
    kase.body === undefined ? undefined : JSON.stringify(resolveSide(kase.body, side));
  return {
    method: route.method,
    realUrl: urlFor(route, kase, "real"),
    mockUrl: urlFor(route, kase, "mock"),
    realBody: body("real"),
    mockBody: body("mock"),
    as: kase.as,
  };
}

/**
 * The real server's answer. Each request gets a fresh request context with
 * the session's saved cookies, so a cookie a response sets (impersonation,
 * sign-out) never reaches another request or the saved session.
 */
export async function askReal(prepared: Prepared): Promise<Answer> {
  const context = await playwrightRequest.newContext({
    baseURL: APP_URL,
    ...(prepared.as === "anonymous" ? {} : { storageState: STATE.session(prepared.as) }),
  });
  try {
    const writes = prepared.method !== "GET" && prepared.method !== "HEAD";
    const response = await context.fetch(prepared.realUrl, {
      method: prepared.method,
      // API.md §1.4: every write carries the JSON content type, even with
      // no body, and the app's own origin.
      headers: writes ? { "content-type": "application/json", origin: APP_URL } : {},
      ...(prepared.realBody !== undefined ? { data: prepared.realBody } : {}),
      maxRedirects: 0,
      failOnStatusCode: false,
    });
    return {
      status: response.status(),
      body: parseBody(await response.text()),
      allow: response.headers()["allow"],
    };
  } finally {
    await context.dispose();
  }
}

/** A fresh Request for the mocks (a body can be read once). */
export function mockRequest(prepared: Prepared): Request {
  return new Request(`${APP_URL}${prepared.mockUrl}`, {
    method: prepared.method,
    headers: { "content-type": "application/json" },
    ...(prepared.mockBody !== undefined ? { body: prepared.mockBody } : {}),
  });
}

export async function askMock(
  mocks: Mocks,
  handlers: TaggedHandler[],
  prepared: Prepared,
): Promise<Answer | undefined> {
  const response = await mocks.answer(handlers, mockRequest(prepared));
  if (!response) return undefined;
  return {
    status: response.status,
    body: parseBody(await response.text()),
    allow: response.headers.get("allow") ?? undefined,
  };
}

// --- comparing ---------------------------------------------------------------

export interface Comparison {
  mismatches: Finding[];
  gaps: GapCandidate[];
  notes: Finding[];
  compared: Set<string>;
}

/**
 * Status, then body: both empty, or both JSON of the same shape. For an
 * error envelope, `error.code` and `error.message` must also be equal: they
 * are contract strings (API.md §1.2), and a page shows the message. A case's
 * `same` adds values that must be equal.
 */
export function compareAnswers(
  real: Answer,
  mock: Answer,
  declarations: Declarations,
  ignore: (path: string) => boolean,
  same?: Case["same"],
): Comparison {
  const out: Comparison = { mismatches: [], gaps: [], notes: [], compared: new Set() };
  if (real.status !== mock.status) {
    out.mismatches.push({
      path: "status",
      message: `the real server answered ${real.status} with ${showBody(real.body)}; the mock answered ${mock.status} with ${showBody(mock.body)}`,
    });
    return out;
  }
  if (real.body.kind !== "json" || mock.body.kind !== "json") {
    if (real.body.kind !== mock.body.kind || real.body.kind === "text") {
      out.mismatches.push({
        path: "body",
        message: `the real server sent ${showBody(real.body)}; the mock sent ${showBody(mock.body)}`,
      });
    }
    return out;
  }
  if (real.status >= 400) {
    const envelope = (value: unknown) =>
      (value as { error?: Record<string, unknown> } | null)?.error ?? {};
    const r = envelope(real.body.value);
    const m = envelope(mock.body.value);
    for (const key of ["code", "message"]) {
      if (typeof r[key] === "string" && typeof m[key] === "string" && r[key] !== m[key]) {
        out.mismatches.push({
          path: `$.error.${key}`,
          message: `the real server's error ${key} is ${JSON.stringify(r[key])}; the mock's is ${JSON.stringify(m[key])}`,
        });
      }
    }
  }
  const shapes = compareShapes(shapeOf(real.body.value), shapeOf(mock.body.value), declarations, ignore);
  out.mismatches.push(...shapes.mismatches);
  out.gaps.push(...shapes.gaps);
  out.notes.push(...shapes.notes);
  if (same) {
    const [r, m] = [real, mock].map((answer) =>
      same.of((answer.body as { value: unknown }).value as never),
    );
    if (JSON.stringify(r) !== JSON.stringify(m)) {
      out.mismatches.push({
        path: same.what,
        message: `the real server's is ${preview(r)}; the mock's is ${preview(m)}`,
      });
    }
  }
  shapes.compared.forEach((path) => out.compared.add(path));
  return out;
}

// --- mapping handlers to routes ---------------------------------------------

/** "GET /props/{}": what a handler and a route have in common when they match. */
export function routeShapeOfHandler(handler: TaggedHandler): string | null {
  const apiPath = mswPathToApiPath(handler.path);
  return apiPath === null ? null : `${handler.method} ${normalise(apiPath)}`;
}

export function routeShapeOfRoute(route: RealRoute): string {
  return `${route.method} ${normalise(route.path)}`;
}

/** The handlers among `handlers` that answer `route`. */
export function handlersFor(route: RealRoute, handlers: TaggedHandler[]): TaggedHandler[] {
  const wanted = routeShapeOfRoute(route);
  return handlers.filter((handler) => routeShapeOfHandler(handler) === wanted);
}

// --- reports -----------------------------------------------------------------

export interface Problem {
  /** The request, as a few indented lines. */
  context: string[];
  findings: Finding[];
}

export function describeRequest(prepared: Prepared, kase: Case): string[] {
  const lines = [
    `case "${kase.name}", as ${kase.as === "anonymous" ? "nobody (signed out)" : `the seeded session "${kase.as}"`}`,
    `  real: ${prepared.method} ${prepared.realUrl}${prepared.realBody ? ` ${preview(JSON.parse(prepared.realBody), 160)}` : ""}`,
    `  mock: ${prepared.method} ${prepared.mockUrl}${prepared.mockBody ? ` ${preview(JSON.parse(prepared.mockBody), 160)}` : ""}`,
  ];
  return lines;
}

/** The whole failure text for one route. */
export function formatReport(route: RealRoute, problems: Problem[]): string {
  const count = problems.reduce((sum, p) => sum + Math.max(p.findings.length, 1), 0);
  const lines = [
    `MOCK TRUTH: ${route.method} ${API_PREFIX}${route.path} (registered in ${route.source}): ${count} problem${count === 1 ? "" : "s"}`,
    `Fix the mock in web/src/mocks to match the real server (never the reverse); if the real server is wrong, add an exclusion naming the finding to EXCLUSIONS in e2e/mock-truth.e2e.ts.`,
    "",
  ];
  problems.forEach((problem, index) => {
    lines.push(`[${index + 1}] ${problem.context[0]}`);
    for (const line of problem.context.slice(1)) lines.push(`    ${line}`);
    for (const finding of problem.findings) {
      // Not "at ...": Playwright takes such lines for a stack trace.
      lines.push(`    - ${finding.path}: ${finding.message}`);
    }
    lines.push("");
  });
  return lines.join("\n");
}
