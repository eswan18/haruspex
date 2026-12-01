/**
 * How often the dashboard's "forecasts open" notice may come back after the
 * reader has put it away, per competition.
 *
 * PLACEHOLDER CADENCE: once per browser session. Putting it away (Not now,
 * the close mark, Escape, or following it into the run) is remembered in
 * sessionStorage, so it stays away until the browser is restarted. This is the
 * one place that decides it; change these two functions to change the rule.
 *
 * Storage can be unavailable (a private window, a blocked origin): then the
 * notice simply is not remembered, and closing it lasts until the next load.
 */
const KEY = (competitionId: number) =>
  `haruspex:forecasts-open-notice:${competitionId}`;

/** Whether the reader has put the notice for this competition away. */
export function isNudgeDismissed(competitionId: number): boolean {
  try {
    return window.sessionStorage.getItem(KEY(competitionId)) !== null;
  } catch {
    return false;
  }
}

/** Remember that the reader put the notice for this competition away. */
export function dismissNudge(competitionId: number): void {
  try {
    window.sessionStorage.setItem(KEY(competitionId), new Date().toISOString());
  } catch {
    // Not remembered; see above.
  }
}
