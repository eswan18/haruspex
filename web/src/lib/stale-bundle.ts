/**
 * Recovery from a deploy that replaced the assets under an open page.
 *
 * Every page is its own hashed chunk, loaded when first visited. After a
 * deploy the old chunk names are gone and the server answers 404 for them, so
 * a page left open across the deploy fails on its next route change. Vite
 * reports that as a `vite:preloadError` event on `window`; the cure is to
 * load the page afresh, which fetches the new `index.html` and the new chunk
 * names.
 *
 * Reload once only. If the chunk still fails moments after a reload (the
 * server really is missing it, or old and new pods are both serving), the
 * error is left to reach the route's error sheet rather than reloading
 * forever. The time of the last reload is kept in `sessionStorage`, which
 * survives the reload and belongs to this tab alone.
 */

/** The `sessionStorage` key holding the time of the last recovery reload. */
export const RELOAD_KEY = "haruspex:stale-bundle-reload";
/** A second failure within this long of a recovery reload is not retried. */
export const RELOAD_WINDOW_MS = 10_000;

/** The parts of `window` this needs, so a test can hand in a fake. */
export interface ReloadTarget {
  addEventListener(type: string, listener: (event: Event) => void): void;
  readonly sessionStorage: Pick<Storage, "getItem" | "setItem">;
  readonly location: Pick<Location, "reload">;
}

/** Listens for `vite:preloadError` on `target` and reloads the page once. */
export function recoverFromStaleBundles(
  target: ReloadTarget,
  now: () => number = Date.now,
): void {
  target.addEventListener("vite:preloadError", () => {
    try {
      const last = Number(target.sessionStorage.getItem(RELOAD_KEY));
      if (last > 0 && now() - last < RELOAD_WINDOW_MS) return;
      target.sessionStorage.setItem(RELOAD_KEY, String(now()));
    } catch {
      // No storage, no guard against a reload loop: leave the error to show.
      return;
    }
    // The event is not cancelled, so the failed import still rejects and the
    // error sheet may show for the moment before the page reloads.
    target.location.reload();
  });
}
