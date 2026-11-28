import { fireEvent, screen, within } from "@testing-library/react";
import type userEvent from "@testing-library/user-event";
import { vi } from "vitest";

/*
 * Shared by the tests of the two new-prop pages (competition and personal).
 * The date-time pickers are Radix popovers over a calendar, so the tests drive
 * them the way a reader does. "Now" is pinned (Date only, so timers and the
 * network keep working) to make "the future" a fixed thing to click.
 */

export const NOW = new Date("2026-06-10T09:00:00Z");

/** Pin `Date`; call in `beforeEach` and pair with `restoreNow` in `afterEach`. */
export function pinNow() {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(NOW);
}
export function restoreNow() {
  vi.useRealTimers();
}

type User = ReturnType<typeof userEvent.setup>;

/**
 * Open the picker whose button says `placeholder`, go `monthsAhead` months on
 * from June 2026, click the named day, then close it.
 */
export async function pickDate(
  user: User,
  placeholder: string,
  { month, day, monthsAhead = 0, hour }: { month: string; day: string; monthsAhead?: number; hour?: string },
) {
  await user.click(screen.getByRole("button", { name: placeholder }));
  for (let i = 0; i < monthsAhead; i++) {
    await user.click(await screen.findByRole("button", { name: /next month/i }));
  }
  await user.click(
    await screen.findByRole("button", { name: new RegExp(`${month} ${day}(st|nd|rd|th), 2026`) }),
  );
  if (hour !== undefined) {
    // A controlled number input that ignores out-of-range text, so it is set
    // in one change rather than typed digit by digit.
    fireEvent.change(screen.getByLabelText("Hour, UTC"), { target: { value: hour } });
  }
  await user.keyboard("{Escape}");
}

/** The deadlines most tests use: 20 June and 5 July 2026, both 12:00 UTC. */
export async function pickBothDates(user: User) {
  await pickDate(user, "When forecasts close", { month: "June", day: "20" });
  await pickDate(user, /When it settles/.source, { month: "July", day: "5", monthsAhead: 1 });
}

export const FORECASTS_DUE = "2026-06-20T12:00:00.000Z";
export const RESOLVES = "2026-07-05T12:00:00.000Z";

export { within };
