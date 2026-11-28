import {
  http,
  HttpResponse,
  type HttpHandler,
  type HttpResponseResolver,
} from "msw";

import type { ErrorCode, ErrorResponse } from "@/api/types.gen";

/*
 * The three helpers every handler is built from. They live apart from
 * `handlers.ts` so the per-resource factories can use them without importing
 * the file that imports them (`handlers.ts` re-exports all of this).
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


type Method = "get" | "post" | "put" | "patch" | "delete";

/**
 * A handler that answers one endpoint with an error envelope, for
 * `server.use(...)` or `renderApp({ handlers })`:
 *
 *   server.use(
 *     failEndpoint("get", "/props", 500, "DATABASE_ERROR", "Failed to fetch props"),
 *     failEndpoint("post", "/props", 400, "VALIDATION_ERROR",
 *       "Please fix the validation errors", { text: ["Too short"] }),
 *   );
 */
export function failEndpoint(
  method: Method,
  path: string,
  status: number,
  code: ErrorCode,
  message: string,
  fields?: Record<string, string[]>,
): HttpHandler {
  const resolver: HttpResponseResolver = () =>
    apiError(status, code, message, fields);
  return http[method](apiPath(path), resolver);
}
