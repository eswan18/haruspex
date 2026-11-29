import type { ErrorCode } from "./types.gen";

/**
 * Every failure of an API call, as one type.
 *
 * `status` is the HTTP status, or 0 when no response arrived at all.
 * `message` is what the reader is shown, verbatim: the API's own
 * `error.message`, or one of the three fixed sentences in
 * `@/lib/thrown-error` when the client had to make the message up (no
 * connection, a non-JSON answer, a write with no session).
 */
export class ApiError extends Error {
  readonly status: number;
  readonly code: ErrorCode;
  /** Field name to messages; present only where the endpoint sends them. */
  readonly fields: Record<string, string[]> | undefined;

  constructor(init: {
    status: number;
    code: ErrorCode;
    message: string;
    fields?: Record<string, string[]>;
    cause?: unknown;
  }) {
    super(init.message, { cause: init.cause });
    this.name = "ApiError";
    this.status = init.status;
    this.code = init.code;
    this.fields = init.fields;
  }
}

export function isApiError(err: unknown): err is ApiError {
  return err instanceof ApiError;
}

/** No session. The guard and `ApiErrorPage` send the reader to /login. */
export function isUnauthenticated(err: unknown): boolean {
  return isApiError(err) && err.status === 401;
}
