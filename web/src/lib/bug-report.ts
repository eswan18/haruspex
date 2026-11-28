/**
 * Where the navbar's bug button sends a report.
 *
 * The old button called `Sentry.sendFeedback` directly. The button talks to
 * this interface instead; `lib/sentry.ts` registers the Sentry-backed
 * reporter (the same `sendFeedback` call) when Sentry starts.
 *
 * Without that, `send` REJECTS, which is what `Sentry.sendFeedback` did when
 * the browser client was not running: the dialog says the report did not
 * send and keeps the reader's text, rather than thanking them for a report
 * that went nowhere.
 */
export interface BugReport {
  message: string;
  name: string;
  email: string;
  /** The page the reader was on. */
  url: string;
  /** Always "navbar-bug-button" today. */
  source: string;
  userId: number;
}

export interface BugReporter {
  /** Resolves once the report is accepted; rejects if it was not. */
  send(report: BugReport): Promise<void>;
}

const notConfigured: BugReporter = {
  send: () =>
    Promise.reject(new Error("Bug reporting is not configured in this build.")),
};

let reporter: BugReporter = notConfigured;

export function setBugReporter(next: BugReporter | null): void {
  reporter = next ?? notConfigured;
}

export function getBugReporter(): BugReporter {
  return reporter;
}
