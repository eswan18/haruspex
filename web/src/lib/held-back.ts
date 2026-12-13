import { getPropStatusFromProp } from "./prop-status";

/**
 * Whether other people's forecasts on a prop, and every average of them, are
 * held back from this reader: they are until forecasting closes or the prop is
 * settled, except from a site admin (docs/rewrite/DECISIONS.md, 87).
 *
 * The server is what holds them back; it sends no average and no one else's
 * row. This is for saying so, instead of showing the reader their own forecast
 * as if it were the field. `at` is when the server answered (a query's
 * `dataUpdatedAt`), not the time of the render: an answer that came before the
 * deadline is still missing everyone else's after it.
 */
export function forecastsHeldBack(
  prop: Parameters<typeof getPropStatusFromProp>[0],
  reader: { is_admin: boolean },
  at: Date | number,
): boolean {
  return (
    !reader.is_admin &&
    getPropStatusFromProp(prop, { currentDate: new Date(at) }) === "open"
  );
}
