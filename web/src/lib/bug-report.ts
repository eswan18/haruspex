/**
 * Where the navbar's bug button sends a report.
 *
 * The old button called `Sentry.sendFeedback` directly. Sentry is not wired
 * into the frontend yet (see the seam in main.tsx), so the button talks to
 * this interface instead and whoever adds Sentry registers the real thing:
 *
 *   setBugReporter({
 *     send: (report) =>
 *       Sentry.sendFeedback(
 *         { message: report.message, name: report.name, email: report.email,
 *           url: report.url, source: report.source,
 *           tags: { user_id: report.userId } },
 *         { includeReplay: true }),
 *   });
 *
 * Until then `send` REJECTS, which is what `Sentry.sendFeedback` did when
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
