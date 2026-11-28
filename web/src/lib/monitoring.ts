/**
 * SENTRY SEAM (see also main.tsx).
 *
 * The old app called `Sentry.captureException` from its two error
 * boundaries. Sentry is not in the frontend yet; the boundaries call this
 * instead, and the task that adds Sentry replaces the reporter in main.tsx
 * with `setErrorReporter(Sentry.captureException)`.
 */
type ErrorReporter = (error: unknown) => void;

let reporter: ErrorReporter = (error) => {
  console.error(error);
};

export function setErrorReporter(next: ErrorReporter): void {
  reporter = next;
}

export function captureException(error: unknown): void {
  reporter(error);
}
