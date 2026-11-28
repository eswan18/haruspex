/**
 * Action result types.
 *
 * Carried over from the old lib/server-action-result.ts so ported components
 * keep reading `result.success` / `result.error`. There are no server actions
 * any more: the API client throws `ApiError`, and `useServerAction` /
 * `settleAction` turn a call into one of these. `safeServerAction` (a
 * server-side helper) was not carried over.
 */

export type ServerActionResult<T> =
  | { success: true; data: T }
  | { success: false; error: string; code?: string };

export type ServerActionResultWithValidation<T> =
  | { success: true; data: T }
  | {
      success: false;
      error: string;
      code?: string;
      validationErrors?: Record<string, string[]>;
    };

/**
 * Helper functions to create consistent result objects
 */
export function success<T>(data: T): ServerActionResult<T> {
  return { success: true, data };
}

export function error(error: string, code?: string): ServerActionResult<never> {
  return { success: false, error, code };
}

export function validationError(
  error: string,
  validationErrors?: Record<string, string[]>,
  code?: string,
): ServerActionResultWithValidation<never> {
  return { success: false, error, validationErrors, code };
}

/**
 * Common error codes for consistent error handling
 */
export const ERROR_CODES = {
  UNAUTHORIZED: "UNAUTHORIZED",
  NOT_FOUND: "NOT_FOUND",
  VALIDATION_ERROR: "VALIDATION_ERROR",
  DATABASE_ERROR: "DATABASE_ERROR",
  UNKNOWN_ERROR: "UNKNOWN_ERROR",
} as const;
