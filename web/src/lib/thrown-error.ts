import {
  error,
  ERROR_CODES,
  type ServerActionResult,
} from "@/lib/server-action-result";

/*
 * Carried over from the old lib/thrown-error.ts. The three messages are the
 * old ones, character for character; what changed is who raises them. In the
 * old app they were recognised from what a server action threw. Here the API
 * client (web/src/api/client.ts) decides which applies and throws an
 * `ApiError` that already carries the right sentence, so `describeThrownError`
 * mostly just reads `err.message`.
 */

/**
 * What to tell a reader whose page is older than the deploy.
 *
 * Old cause: a server action ID the new pods did not have. New cause: the API
 * answered with something that is not JSON (most often the frontend's own
 * index.html, served for a path this bundle believes is an endpoint), which
 * means the bundle and the server disagree about the API.
 */
export const STALE_PAGE_MESSAGE =
  "Haruspex was updated while this page was open. Copy anything you want to keep, reload the page, and try again.";

/**
 * What a form shows when a write finds the session gone. The old proxy
 * answered a signed-out server action with this as a 401 text/plain body; the
 * client now uses it for any 401 on a non-GET request.
 */
export const SIGNED_OUT_MESSAGE =
  "You've been signed out. Sign in again to send this.";

/**
 * A request that never got an answer: the connection dropped, the device went
 * offline, or the page was leaving.
 */
export const NETWORK_MESSAGE =
  "Couldn't reach Haruspex. Check your connection and try again.";

const NETWORK_FAILURES = new Set([
  "Load failed", // Safari
  "Failed to fetch", // Chrome
  "NetworkError when attempting to fetch resource.", // Firefox
]);

function isNetworkError(err: Error): boolean {
  return err instanceof TypeError && NETWORK_FAILURES.has(err.message);
}

export function isSignedOutError(err: unknown): boolean {
  return err instanceof Error && err.message === SIGNED_OUT_MESSAGE;
}

export function describeThrownError(
  err: unknown,
  fallback = "Something went wrong.",
): string {
  if (!(err instanceof Error)) return fallback;
  if (/Server Action .* was not found on the server/.test(err.message)) {
    return STALE_PAGE_MESSAGE;
  }
  if (isNetworkError(err)) return NETWORK_MESSAGE;
  return err.message;
}

/**
 * Calls an API function and always resolves, with a failed result in place
 * of a throw: the old `settleAction`, for calls a component makes on its own
 * (a toggle, an effect) and reads as `if (!result.success)`.
 *
 * Difference from the old one: the old server actions already returned a
 * result and this only caught the rare throw. The API functions in
 * web/src/api return the bare value and throw `ApiError`, so this is now what
 * builds the result: `settleAction(() => api.post(...))` resolves to
 * `{ success: true, data }` or `{ success: false, error, code }`, where
 * `error` is the API's message and `code` its error code (UNKNOWN_ERROR for
 * anything that is not an `ApiError`).
 *
 * Forms go through `useServerAction`, which handles this itself.
 */
export async function settleAction<T>(
  call: () => Promise<T>,
): Promise<ServerActionResult<T>> {
  try {
    return { success: true, data: await call() };
  } catch (err) {
    const code =
      err instanceof Error && "code" in err && typeof err.code === "string"
        ? err.code
        : ERROR_CODES.UNKNOWN_ERROR;
    return error(describeThrownError(err), code);
  }
}
