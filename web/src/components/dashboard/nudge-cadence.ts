/**
 * Whether the dashboard's "forecasts open" dialog has been put away, per
 * competition.
 *
 * The dialog is shown once. Putting it away (Not now, the close mark, Escape,
 * or following it into the run) is remembered in localStorage and it never
 * opens for that competition again in this browser; from then on the
 * dashboard carries a band instead, until the reader owes nothing there or
 * forecasting closes. This is the one place that decides it.
 *
 * Storage can be unavailable (a private window, a blocked origin): then the
 * dismissal is not remembered, and the dialog returns on the next load.
 */
const KEY = (competitionId: number) =>
  `haruspex:forecasts-open-notice:${competitionId}`;

/** Whether the reader has put the notice for this competition away. */
export function isNudgeDismissed(competitionId: number): boolean {
  try {
    return window.localStorage.getItem(KEY(competitionId)) !== null;
  } catch {
    return false;
  }
}

/** Remember that the reader put the notice for this competition away. */
export function dismissNudge(competitionId: number): void {
  try {
    window.localStorage.setItem(KEY(competitionId), new Date().toISOString());
  } catch {
    // Not remembered; see above.
  }
}
