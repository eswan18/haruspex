import {
  NETWORK_MESSAGE,
  SIGNED_OUT_MESSAGE,
  STALE_PAGE_MESSAGE,
} from "@/lib/thrown-error";

import { reviveDates } from "./dates";
import { ApiError } from "./errors";
import type { ErrorBody, ErrorCode } from "./types.gen";

/**
 * The one way the frontend talks to the API (docs/rewrite/API.md §1).
 *
 * - Same origin, always: paths are relative to `/api/v1` and the session
 *   cookie rides along (`credentials: "same-origin"`).
 * - Success is the bare JSON result, with every timestamp revived to a `Date`
 *   (./dates.ts); 204 resolves to `undefined`.
 * - Every failure is thrown as an `ApiError`. Nothing else is ever thrown,
 *   except an `AbortError` when the caller's own signal aborts.
 *
 * How failures become messages:
 *
 * | What happened                                  | status | message                         |
 * |------------------------------------------------|--------|---------------------------------|
 * | error envelope                                 | as sent| the envelope's, verbatim        |
 * | ...but 401 on a non-GET (a write, signed out)  | 401    | SIGNED_OUT_MESSAGE              |
 * | fetch rejected (offline, dropped, DNS)         | 0      | NETWORK_MESSAGE                 |
 * | 502/503/504 that is not JSON (ingress, tunnel) | as sent| NETWORK_MESSAGE                 |
 * | any other answer that is not JSON              | as sent| STALE_PAGE_MESSAGE              |
 * | 401 that is not JSON, on a non-GET             | 401    | SIGNED_OUT_MESSAGE              |
 *
 * The non-JSON case is the SPA's "stale page": the server falls back to
 * index.html for any path it does not know, so HTML where JSON was expected
 * means this bundle and the server disagree about the API.
 */

export const API_BASE = "/api/v1";

export type QueryValue = string | number | boolean | null | undefined;

/** An array is a repeated parameter (`?resolution=true&resolution=null`). */
export type QueryParam = QueryValue | readonly QueryValue[];

export interface RequestOptions {
  /** Query parameters; `undefined` members are left out, `null` is sent as the string "null", an array is repeated. */
  query?: Record<string, QueryParam>;
  /** JSON body. `Date`s are written as RFC 3339 strings. */
  body?: unknown;
  signal?: AbortSignal;
}

type Method = "GET" | "POST" | "PATCH" | "PUT" | "DELETE";

const ERROR_CODES: ReadonlySet<string> = new Set<ErrorCode>([
  "UNAUTHORIZED",
  "NOT_FOUND",
  "VALIDATION_ERROR",
  "DATABASE_ERROR",
  "UNKNOWN_ERROR",
]);

function buildUrl(path: string, query?: Record<string, QueryParam>): string {
  // Absolute, so it also resolves under Node's fetch in tests.
  const url = new URL(API_BASE + path, window.location.origin);
  if (query) {
    for (const [key, value] of Object.entries(query)) {
      if (value === undefined) continue;
      if (Array.isArray(value)) {
        for (const item of value as readonly QueryValue[]) {
          if (item !== undefined) url.searchParams.append(key, String(item));
        }
        continue;
      }
      url.searchParams.set(key, String(value));
    }
  }
  return url.toString();
}

function isJson(response: Response): boolean {
  const type = response.headers.get("content-type") ?? "";
  return /^application\/([\w.+-]+\+)?json\b/i.test(type.trim());
}

function isErrorBody(value: unknown): value is ErrorBody {
  if (typeof value !== "object" || value === null) return false;
  const body = value as Record<string, unknown>;
  return (
    typeof body.code === "string" &&
    ERROR_CODES.has(body.code) &&
    typeof body.message === "string"
  );
}

function codeForStatus(status: number): ErrorCode {
  if (status === 401 || status === 403) return "UNAUTHORIZED";
  if (status === 404) return "NOT_FOUND";
  if (status === 400) return "VALIDATION_ERROR";
  return "UNKNOWN_ERROR";
}

/** The message for an answer that is not a JSON envelope. */
function unreadable(status: number, write: boolean): ApiError {
  let message = STALE_PAGE_MESSAGE;
  if (status === 401 && write) message = SIGNED_OUT_MESSAGE;
  else if (status === 502 || status === 503 || status === 504) {
    message = NETWORK_MESSAGE;
  }
  return new ApiError({ status, code: codeForStatus(status), message });
}

/**
 * Whether a rejection is the caller's own cancellation. Asked of the signal
 * first and the error's name second, not `instanceof DOMException`: the
 * error can come from another realm's DOMException.
 */
function isAbort(err: unknown, signal: AbortSignal | undefined): boolean {
  if (signal?.aborted) return true;
  return (
    typeof err === "object" &&
    err !== null &&
    "name" in err &&
    err.name === "AbortError"
  );
}

let pageAccount: string | null = null;
let sessionGeneration = 0;
let refreshingAccount = false;
let renewal: Promise<Response> | undefined;
let lockTail = Promise.resolve();

function sessionLock<T>(operation: () => Promise<T>): Promise<T> {
  if (navigator.locks)
    return navigator.locks.request("haruspex-session", operation);
  const result = lockTail.then(operation);
  lockTail = result.then(
    () => {},
    () => {},
  );
  return result;
}

/**
 * How long a renewal may take before this page gives up on it. The server
 * bounds a renewal at about 20 s (identity's 15 s plus its claim's margin), so
 * anything slower is a request that is not coming back; and it runs while
 * holding the cross-tab lock, so without a limit one hung renewal would stall
 * every tab's renewals and sign-out for as long as the browser let it hang.
 */
export const RENEWAL_TIMEOUT_MS = 25_000;

/**
 * Rotates the session once for every request that is waiting on it, holding
 * the cross-tab lock while it does.
 *
 * It is a keepalive request, so it outlives a navigation away from this page
 * and its new cookies still land (the old refresh token is single-use, so a
 * renewal cut off after identity rotated it would sign the reader out). Its own
 * timeout signal, not any caller's: one caller giving up must not cancel the
 * rotation the others share. A keepalive request still honours its signal
 * while the page lives; when the page goes, the timer goes with it and the
 * request carries on, which is the point of keepalive.
 *
 * A timeout rejects like any renewal that got no answer, so the waiting
 * requests fail with the network message; the rejection is rewrapped so that
 * an abort here can never be taken for a caller's own cancellation.
 */
function renewSession(): Promise<Response> {
  renewal ??= sessionLock(() =>
    fetch(buildUrl("/session/renew"), {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      keepalive: true,
      headers: { "Content-Type": "application/json" },
      signal: AbortSignal.timeout(RENEWAL_TIMEOUT_MS),
    }),
  )
    .catch((err: unknown) => {
      throw new Error("Session renewal failed", { cause: err });
    })
    .finally(() => {
      renewal = undefined;
    });
  return renewal;
}

/**
 * How long a request answered "the account changed" waits for the reload it
 * started before failing after all. A reload normally replaces the page well
 * within this, so the caller never renders an error that would flash before
 * the page goes; if the reload does not happen (a browser that blocks it, or
 * a test environment), the request still fails rather than hanging forever.
 */
export const RELOAD_GRACE_MS = 10_000;

/** Waits `RELOAD_GRACE_MS`, or until `signal` aborts, whichever is first. */
function awaitReload(signal: AbortSignal | undefined): Promise<void> {
  return new Promise((resolve) => {
    if (signal?.aborted) return resolve();
    const timer = setTimeout(done, RELOAD_GRACE_MS);
    signal?.addEventListener("abort", done, { once: true });
    function done() {
      clearTimeout(timer);
      signal?.removeEventListener("abort", done);
      resolve();
    }
  });
}

export async function request<T>(
  method: Method,
  path: string,
  options: RequestOptions = {},
): Promise<T> {
  const write = method !== "GET";
  const headers: Record<string, string> = {
    Accept: "application/json",
    "Haruspex-Session": "defer-renewal",
  };
  const generation = sessionGeneration;
  const loadingNewAccount = path === "/me" && refreshingAccount;
  if (!loadingNewAccount && pageAccount !== null)
    headers["Haruspex-Account"] = pageAccount;
  // API.md §1.4: every non-GET must say application/json, even with no body.
  // The same-origin half of that rule (Origin / Sec-Fetch-Site) is the
  // browser's doing.
  if (write) headers["Content-Type"] = "application/json";

  let response: Response;
  try {
    const send = () =>
      fetch(buildUrl(path, options.query), {
        method,
        headers,
        credentials: "same-origin",
        cache: "no-store",
        body:
          options.body === undefined ? undefined : JSON.stringify(options.body),
        signal: options.signal,
      });
    response = path === "/logout" ? await sessionLock(send) : await send();
    if (
      response.status === 428 &&
      response.headers.get("Haruspex-Session") === "renew"
    ) {
      const renewed = await renewSession();
      options.signal?.throwIfAborted();
      // Only this pre-handler challenge allows a write to be sent again.
      if (renewed.ok && renewed.status !== 204)
        throw new Error("Unexpected renewal response");
      response = renewed.status === 204 ? await send() : renewed.clone();
    }
  } catch (err) {
    // The caller cancelled (TanStack Query does on unmount): not a failure.
    if (isAbort(err, options.signal)) throw err;
    throw new ApiError({
      status: 0,
      code: "UNKNOWN_ERROR",
      message: NETWORK_MESSAGE,
      cause: err,
    });
  }

  if (
    response.status === 409 &&
    response.headers.get("Haruspex-Session") === "changed"
  ) {
    // Another tab signed in or out, or started or stopped impersonating:
    // this page belongs to the old account. Reload it, and hold this request
    // until the reload takes the page away, so no caller shows an error toast
    // or sheet for the moment before it goes.
    window.location.reload();
    await awaitReload(options.signal);
    options.signal?.throwIfAborted();
  }
  if (response.status === 204) {
    if (write && (path === "/logout" || path === "/impersonation")) {
      ++sessionGeneration;
      refreshingAccount = true;
    }
    return undefined as T;
  }

  if (!isJson(response)) throw unreadable(response.status, write);

  let parsed: unknown;
  try {
    parsed = await response.json();
  } catch (err) {
    if (isAbort(err, options.signal)) throw err;
    throw unreadable(response.status, write);
  }

  if (response.ok) {
    if (
      path === "/me" &&
      method === "GET" &&
      generation === sessionGeneration
    ) {
      pageAccount = response.headers.get("Haruspex-Account");
      refreshingAccount = false;
    }
    return reviveDates(parsed) as T;
  }

  const body =
    typeof parsed === "object" && parsed !== null && "error" in parsed
      ? parsed.error
      : undefined;
  if (!isErrorBody(body)) throw unreadable(response.status, write);

  throw new ApiError({
    status: response.status,
    code: body.code,
    // A write that finds the session gone always says the same thing, as the
    // old proxy did, whatever the endpoint's own first message is.
    message:
      response.status === 401 && write ? SIGNED_OUT_MESSAGE : body.message,
    fields: body.fields,
  });
}

/** `api.get<Me>("/me")`. One method per verb; all go through `request`. */
export const api = {
  get: <T>(path: string, options?: Omit<RequestOptions, "body">) =>
    request<T>("GET", path, options),
  post: <T = void>(path: string, body?: unknown, options?: RequestOptions) =>
    request<T>("POST", path, { ...options, body }),
  patch: <T = void>(path: string, body?: unknown, options?: RequestOptions) =>
    request<T>("PATCH", path, { ...options, body }),
  put: <T = void>(path: string, body?: unknown, options?: RequestOptions) =>
    request<T>("PUT", path, { ...options, body }),
  delete: <T = void>(path: string, options?: RequestOptions) =>
    request<T>("DELETE", path, options),
};
