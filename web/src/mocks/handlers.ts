import { http, HttpResponse, type HttpHandler } from "msw";

import type {
  AppConfig,
  CompetitionWithRole,
  ErrorCode,
  ErrorResponse,
  VUser,
} from "@/api/types.gen";

import { competitionList, config as defaultConfig, meFor, users } from "./fixtures";

/*
 * The mock API: MSW request handlers for `/api/v1`, for component tests now
 * and Storybook later.
 *
 * How to extend it (later tasks):
 *   - One exported factory per resource, in a file beside this one
 *     (`mocks/props.ts`, `mocks/forecasts.ts`, ...), each returning
 *     `HttpHandler[]` and taking the data it should serve. Build paths with
 *     `apiPath`, failures with `apiError`.
 *   - Add the factory's default call to `defaultHandlers` below, so every
 *     test starts from a mock API that answers every endpoint a page calls.
 *   - A test that needs a different world passes its own handlers to
 *     `server.use(...)` (or to `renderApp({ handlers })`); those win over the
 *     defaults for that test only.
 *
 * Nothing here imports from `msw/node` or `msw/browser`: the same handlers
 * serve the Node server in `./server.ts` and a browser worker.
 */

/** `apiPath("/me")` → a pattern matching `/api/v1/me` on any origin. */
export function apiPath(path: string): string {
  return `*/api/v1${path}`;
}

/** An error envelope (API.md §1.2) with its status. */
export function apiError(
  status: number,
  code: ErrorCode,
  message: string,
  fields?: Record<string, string[]>,
) {
  const body: ErrorResponse = { error: { code, message, ...(fields && { fields }) } };
  return HttpResponse.json(body, { status });
}

/** 204, for the endpoints that answer with no body. */
export function noContent() {
  return new HttpResponse(null, { status: 204 });
}

export interface SessionOptions {
  /** Who is signed in; `null` for nobody. Default: an ordinary member. */
  user?: VUser | null;
  /** Whether the real user is an admin viewing as `user`. */
  impersonating?: boolean;
  /** Flags that are on for the reader (E40). Default: none. */
  flags?: Record<string, boolean>;
  /** What E1 returns. Default: the three fixture competitions. */
  competitions?: CompetitionWithRole[];
  config?: AppConfig;
}

/**
 * Everything the shell calls: `/me`, `/config`, the reader's feature flags,
 * the competitions list for the navbar, sign-out and impersonation.
 */
export function sessionHandlers(options: SessionOptions = {}): HttpHandler[] {
  const user = options.user === undefined ? users.member : options.user;
  const flags = options.flags ?? {};
  // An anonymous caller only ever sees public competitions (E1).
  const visible = (options.competitions ?? competitionList).filter(
    (competition) => user !== null || !competition.is_private,
  );

  return [
    http.get(apiPath("/me"), () =>
      HttpResponse.json(meFor(user, options.impersonating ?? false)),
    ),
    http.get(apiPath("/config"), () =>
      HttpResponse.json(options.config ?? defaultConfig),
    ),
    http.get(apiPath("/me/feature-flags/:name"), ({ params }) => {
      if (user === null) return apiError(401, "UNAUTHORIZED", "Unauthorized");
      return HttpResponse.json({ enabled: flags[String(params.name)] ?? false });
    }),
    http.get(apiPath("/competitions"), () => HttpResponse.json(visible)),
    http.post(apiPath("/logout"), () => noContent()),
    http.post(apiPath("/impersonation"), () => noContent()),
    http.delete(apiPath("/impersonation"), () => noContent()),
  ];
}

/** The world a test starts in: an ordinary member, signed in. */
export const defaultHandlers: HttpHandler[] = [...sessionHandlers()];
