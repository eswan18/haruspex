import { describe, expect, it } from "vitest";

import { isDateKey, parseApiDate, reviveDates } from "./dates";

describe("parseApiDate", () => {
  it.each([
    ["2026-11-27T12:34:56Z", "2026-11-27T12:34:56.000Z"],
    ["2026-11-27T12:34:56.789Z", "2026-11-27T12:34:56.789Z"],
    // Go sends up to nanoseconds; a Date keeps milliseconds.
    ["2026-11-27T12:34:56.789123Z", "2026-11-27T12:34:56.789Z"],
    ["2026-11-27T12:34:56.5Z", "2026-11-27T12:34:56.500Z"],
    ["2027-01-31T23:59:00-05:00", "2027-02-01T04:59:00.000Z"],
  ])("parses %s", (input, iso) => {
    expect(parseApiDate(input).toISOString()).toBe(iso);
  });

  it.each(["2026-11-27", "2026-11-27T12:34:56", "yesterday", ""])(
    "refuses %j",
    (input) => {
      expect(() => parseApiDate(input)).toThrow(/RFC 3339/);
    },
  );
});

describe("isDateKey", () => {
  it("knows every datetime member name in API.md §3", () => {
    for (const key of [
      "created_at",
      "updated_at",
      "deactivated_at",
      "decided_at",
      "forecast_created_at",
      "forecast_updated_at",
      "membership_created_at",
      "membership_updated_at",
      "resolution_created_at",
      "resolution_updated_at",
      "end_date",
      "forecasts_open_date",
      "forecasts_close_date",
      "forecasts_due_date",
      "resolution_due_date",
      "prop_forecasts_due_date",
      "prop_resolution_due_date",
      "competition_forecasts_open_date",
      "competition_forecasts_close_date",
      "as_of",
      "start",
    ]) {
      expect(isDateKey(key), key).toBe(true);
    }
  });

  it("leaves text members alone", () => {
    for (const key of ["name", "prop_text", "notes", "email", "format"]) {
      expect(isDateKey(key), key).toBe(false);
    }
  });
});

describe("reviveDates", () => {
  it("revives nested members and arrays, in place", () => {
    const body = {
      user: { id: 1, created_at: "2026-01-05T12:00:00Z", deactivated_at: null },
      daily: [{ start: "2026-11-01T00:00:00Z", count: 3 }],
    };
    const revived = reviveDates(body) as unknown as {
      user: { created_at: Date; deactivated_at: null };
      daily: { start: Date; count: number }[];
    };
    expect(revived).toBe(body);
    expect(revived.user.created_at).toEqual(new Date("2026-01-05T12:00:00Z"));
    expect(revived.user.deactivated_at).toBeNull();
    expect(revived.daily[0].start).toEqual(new Date("2026-11-01T00:00:00Z"));
    expect(revived.daily[0].count).toBe(3);
  });

  it("needs the name and the shape both", () => {
    const body = {
      prop_text: "2026-11-27T12:34:56Z",
      end_date: "sometime next year",
    };
    expect(reviveDates(body)).toEqual({
      prop_text: "2026-11-27T12:34:56Z",
      end_date: "sometime next year",
    });
  });

  it("passes scalars and null through", () => {
    expect(reviveDates(null)).toBeNull();
    expect(reviveDates(true)).toBe(true);
    expect(reviveDates("2026-11-27T12:34:56Z")).toBe("2026-11-27T12:34:56Z");
  });
});
