import type { ReactNode } from "react";
import { QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { PropOptionSummary, PropWithUserForecast } from "@/api/types.gen";
import {
  choiceOptions,
  propOptionSummary,
  propWithUserForecast,
} from "@/mocks/builders";
import { apiPath } from "@/mocks/handlers";
import { server } from "@/mocks/server";
import { createTestQueryClient } from "@/test/render";

import { entryTotalPercent } from "./choice-entry";
import { useChoiceForecastEntry } from "./use-choice-forecast-entry";

/*
 * The entry follows the reader's saved forecast, not the identity of the
 * options array a refetch hands down. Each test rerenders the hook with the
 * prop as a refetch would deliver it: a fresh object every time.
 */

const RED = 101;
const GREEN = 102;
const BLUE = 103;

/** The pick-one prop as the server holds it, with `saved` as the reader's forecast. */
function served(
  saved: Record<number, number | null> = {},
  options: PropOptionSummary[] = choiceOptions,
  community: number | null = null,
): PropWithUserForecast {
  return propWithUserForecast({
    prop_id: 41,
    prop_kind: "one_of",
    options: options.map((o) => ({
      ...o,
      user_forecast: saved[o.option_id] ?? null,
      community_average: community,
    })),
  });
}

function setup(initial: PropWithUserForecast) {
  const client = createTestQueryClient();
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>{children}</QueryClientProvider>
  );
  return renderHook(
    ({ prop }: { prop: PropWithUserForecast }) => useChoiceForecastEntry(prop),
    { wrapper, initialProps: { prop: initial } },
  );
}

const SAVED = { [RED]: 0.5, [GREEN]: 0.3, [BLUE]: 0.2 };

describe("useChoiceForecastEntry: following the server", () => {
  it("keeps a half entry when a refetch only moves the community average", () => {
    const { result, rerender } = setup(served());
    act(() => result.current.setValue(RED, 0.5));
    rerender({ prop: served({}, choiceOptions, 0.4) });
    expect(result.current.values).toEqual({ [RED]: 0.5, [GREEN]: null, [BLUE]: null });
    expect(result.current.hasChanges).toBe(true);
  });

  it("takes the saved values when the entry is untouched", () => {
    const { result, rerender } = setup(served());
    rerender({ prop: served(SAVED) });
    expect(result.current.values).toEqual(SAVED);
    expect(result.current.hasChanges).toBe(false);
  });

  it("keeps the reader's edits when another device saves the same prop", () => {
    const { result, rerender } = setup(served(SAVED));
    act(() => result.current.setValue(RED, 0.6));
    act(() => result.current.setValue(GREEN, 0.2));
    rerender({ prop: served({ [RED]: 0.1, [GREEN]: 0.1, [BLUE]: 0.8 }) });
    expect(result.current.values).toEqual({ [RED]: 0.6, [GREEN]: 0.2, [BLUE]: 0.2 });
    // Unsaved against the new saved values, so Save and Cancel stay offered.
    expect(result.current.hasChanges).toBe(true);
    // And a later change from that device still does not overwrite them.
    rerender({ prop: served({ [RED]: 0.2, [GREEN]: 0.2, [BLUE]: 0.6 }) });
    expect(result.current.values).toEqual({ [RED]: 0.6, [GREEN]: 0.2, [BLUE]: 0.2 });
  });

  it("an entry edited back to what was saved counts as untouched", () => {
    const { result, rerender } = setup(served(SAVED));
    act(() => result.current.setValue(RED, 0.6));
    act(() => result.current.setValue(RED, 0.5));
    const other = { [RED]: 0.1, [GREEN]: 0.1, [BLUE]: 0.8 };
    rerender({ prop: served(other) });
    expect(result.current.values).toEqual(other);
  });

  it("follows the server again after Cancel", () => {
    const { result, rerender } = setup(served(SAVED));
    act(() => result.current.setValue(RED, 0.6));
    act(() => result.current.cancel());
    expect(result.current.values).toEqual(SAVED);
    const other = { [RED]: 0.1, [GREEN]: 0.1, [BLUE]: 0.8 };
    rerender({ prop: served(other) });
    expect(result.current.values).toEqual(other);
  });

  it("shows what the server stored after the reader's own save", async () => {
    server.use(
      http.put(apiPath("/props/41/choice-forecast"), () =>
        HttpResponse.json({ id: 301 }),
      ),
    );
    const { result, rerender } = setup(served());
    act(() => result.current.setValue(RED, 0.5));
    act(() => result.current.setValue(GREEN, 0.3));
    act(() => result.current.setValue(BLUE, 0.2));
    let ok = false;
    await act(async () => {
      ok = await result.current.save();
    });
    expect(ok).toBe(true);
    // The refetch: the server stored something else (say, it rounded).
    const stored = { [RED]: 0.49, [GREEN]: 0.31, [BLUE]: 0.2 };
    rerender({ prop: served(stored) });
    expect(result.current.values).toEqual(stored);
    expect(result.current.hasChanges).toBe(false);
  });

  it("keeps an edit made while the reader's own save was on its way", async () => {
    server.use(
      http.put(apiPath("/props/41/choice-forecast"), () =>
        HttpResponse.json({ id: 301 }),
      ),
    );
    const { result, rerender } = setup(served());
    act(() => result.current.setValue(RED, 0.5));
    act(() => result.current.setValue(GREEN, 0.3));
    act(() => result.current.setValue(BLUE, 0.2));
    await act(async () => {
      const saving = result.current.save();
      result.current.setValue(RED, 0.4);
      await saving;
    });
    rerender({ prop: served(SAVED) });
    expect(result.current.values).toEqual({ [RED]: 0.4, [GREEN]: 0.3, [BLUE]: 0.2 });
    expect(result.current.hasChanges).toBe(true);
  });

  it("keeps the entry after a failed save, and still follows nothing but the saved values", async () => {
    server.use(
      http.put(apiPath("/props/41/choice-forecast"), () => HttpResponse.error()),
    );
    const { result, rerender } = setup(served());
    act(() => result.current.setValue(RED, 0.5));
    act(() => result.current.setValue(GREEN, 0.5));
    act(() => result.current.setValue(BLUE, 0));
    let ok = true;
    await act(async () => {
      ok = await result.current.save();
    });
    expect(ok).toBe(false);
    rerender({ prop: served({}, choiceOptions, 0.3) });
    expect(result.current.values).toEqual({ [RED]: 0.5, [GREEN]: 0.5, [BLUE]: 0 });
  });
});

describe("useChoiceForecastEntry: options changed while editing", () => {
  const YELLOW = 104;
  const withYellow = [
    ...choiceOptions,
    propOptionSummary({ option_id: YELLOW, text: "Yellow", position: 3 }),
  ];

  it("drops a removed option's value, so it no longer counts in the total", () => {
    const { result, rerender } = setup(served());
    act(() => result.current.setValue(RED, 0.5));
    act(() => result.current.setValue(BLUE, 0.3));
    rerender({ prop: served({}, choiceOptions.filter((o) => o.option_id !== BLUE)) });
    expect(result.current.optionIds).toEqual([RED, GREEN]);
    expect(result.current.values).toEqual({ [RED]: 0.5, [GREEN]: null });
    expect(entryTotalPercent(result.current.values)).toBe(50);
    expect(result.current.canSave).toBe(false);
  });

  it("adds a new option unset, so a pick-one entry cannot be saved until it is placed", () => {
    const { result, rerender } = setup(served());
    act(() => result.current.setValue(RED, 0.5));
    act(() => result.current.setValue(GREEN, 0.3));
    act(() => result.current.setValue(BLUE, 0.2));
    expect(result.current.canSave).toBe(true);
    rerender({ prop: served({}, withYellow) });
    expect(result.current.values).toEqual({
      [RED]: 0.5,
      [GREEN]: 0.3,
      [BLUE]: 0.2,
      [YELLOW]: null,
    });
    expect(result.current.canSave).toBe(false);
    act(() => result.current.setValue(YELLOW, 0));
    expect(result.current.canSave).toBe(true);
  });

  it("an untouched entry simply takes the new list", () => {
    const { result, rerender } = setup(served(SAVED));
    rerender({ prop: served(SAVED, withYellow) });
    expect(result.current.values).toEqual({ ...SAVED, [YELLOW]: null });
    expect(result.current.hasChanges).toBe(false);
  });
});
