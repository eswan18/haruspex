import { describe, expect, it, vi } from "vitest";

import {
  RELOAD_KEY,
  RELOAD_WINDOW_MS,
  recoverFromStaleBundles,
  type ReloadTarget,
} from "./stale-bundle";

/** A window with a working sessionStorage and a reload that only counts. */
function fakeWindow(storage: Pick<Storage, "getItem" | "setItem"> = memory()) {
  const listeners = new Map<string, ((event: Event) => void)[]>();
  const reload = vi.fn();
  const target: ReloadTarget = {
    addEventListener(type, listener) {
      listeners.set(type, [...(listeners.get(type) ?? []), listener]);
    },
    sessionStorage: storage,
    location: { reload },
  };
  const fire = (type = "vite:preloadError") => {
    const event = new Event(type, { cancelable: true });
    for (const listener of listeners.get(type) ?? []) listener(event);
    return event;
  };
  return { target, reload, fire, storage };
}

function memory(): Pick<Storage, "getItem" | "setItem"> {
  const values = new Map<string, string>();
  return {
    getItem: (key) => values.get(key) ?? null,
    setItem: (key, value) => void values.set(key, value),
  };
}

describe("recoverFromStaleBundles", () => {
  it("reloads the page when a chunk fails to load, and records when", () => {
    const { target, reload, fire, storage } = fakeWindow();
    recoverFromStaleBundles(target, () => 1_000_000);

    const event = fire();

    expect(reload).toHaveBeenCalledTimes(1);
    expect(storage.getItem(RELOAD_KEY)).toBe("1000000");
    // Not cancelled: the failed import still rejects, as it would without us.
    expect(event.defaultPrevented).toBe(false);
  });

  it("does not reload again when the chunk still fails just after a reload", () => {
    const { target, reload, fire, storage } = fakeWindow();
    // The page reloaded 3 s ago (the value survives a reload in sessionStorage).
    storage.setItem(RELOAD_KEY, String(1_000_000 - 3_000));
    recoverFromStaleBundles(target, () => 1_000_000);

    fire();

    expect(reload).not.toHaveBeenCalled();
    expect(storage.getItem(RELOAD_KEY)).toBe(String(1_000_000 - 3_000));
  });

  it("reloads once per failure burst: a second failure in the same window is left alone", () => {
    let now = 1_000_000;
    const { target, reload, fire } = fakeWindow();
    recoverFromStaleBundles(target, () => now);

    fire();
    now += 500;
    fire();

    expect(reload).toHaveBeenCalledTimes(1);
  });

  it("reloads again for a failure after the window has passed (a later deploy)", () => {
    let now = 1_000_000;
    const { target, reload, fire, storage } = fakeWindow();
    recoverFromStaleBundles(target, () => now);

    fire();
    now += RELOAD_WINDOW_MS;
    fire();

    expect(reload).toHaveBeenCalledTimes(2);
    expect(storage.getItem(RELOAD_KEY)).toBe(String(now));
  });

  it("does not reload when sessionStorage is unusable, since nothing would stop a loop", () => {
    const broken = {
      getItem: () => null,
      setItem: () => {
        throw new DOMException("quota", "QuotaExceededError");
      },
    };
    const { target, reload, fire } = fakeWindow(broken);
    recoverFromStaleBundles(target);

    fire();

    expect(reload).not.toHaveBeenCalled();
  });

  it("treats an unreadable stored value as no earlier reload", () => {
    const { target, reload, fire, storage } = fakeWindow();
    storage.setItem(RELOAD_KEY, "not a number");
    recoverFromStaleBundles(target, () => 1_000_000);

    fire();

    expect(reload).toHaveBeenCalledTimes(1);
  });

  it("listens for nothing but vite:preloadError", () => {
    const { target, reload, fire } = fakeWindow();
    recoverFromStaleBundles(target);

    fire("error");
    fire("unhandledrejection");

    expect(reload).not.toHaveBeenCalled();
  });

  it("works on a real window's event", () => {
    const reload = vi.fn();
    const target: ReloadTarget = {
      addEventListener: window.addEventListener.bind(window),
      sessionStorage: window.sessionStorage,
      location: { reload },
    };
    window.sessionStorage.removeItem(RELOAD_KEY);
    recoverFromStaleBundles(target);

    window.dispatchEvent(new Event("vite:preloadError", { cancelable: true }));

    expect(reload).toHaveBeenCalledTimes(1);
    expect(window.sessionStorage.getItem(RELOAD_KEY)).not.toBeNull();
    window.sessionStorage.removeItem(RELOAD_KEY);
  });
});
