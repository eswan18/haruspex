/**
 * Where the two error boundaries report. `lib/sentry.ts` registers Sentry
 * here when it starts (`setErrorReporter`); until then, and always in local
 * development and tests, errors go to the console.
 *
 * `isReportingEnabled` says whether a report really goes anywhere, so the
 * error sheets only claim "The failure has been reported." when it is true.
 */
type ErrorReporter = (error: unknown) => void;

const consoleReporter: ErrorReporter = (error) => {
  console.error(error);
};

let reporter: ErrorReporter = consoleReporter;
let enabled = false;

/** Registers a reporter that delivers somewhere other than the console. */
export function setErrorReporter(next: ErrorReporter): void {
  reporter = next;
  enabled = true;
}

/** Back to the console stand-in (for tests). */
export function resetErrorReporter(): void {
  reporter = consoleReporter;
  enabled = false;
}

/** Whether `captureException` reaches a remote service. */
export function isReportingEnabled(): boolean {
  return enabled;
}

export function captureException(error: unknown): void {
  reporter(error);
}
