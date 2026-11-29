import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { getBrowserTimezone } from "@/hooks/getBrowserTimezone";
import { formatDate, formatDateTime } from "@/lib/time-utils";

import { LocalDate } from "./local-date";

// 03:30 UTC on 2 Sep is still 1 Sep in New York and already 2 Sep in Tokyo.
const instant = new Date("2026-09-02T03:30:00Z");

/** Makes the browser report `timeZone`, as a reader's machine would. */
function browserIn(timeZone: string) {
  const RealDateTimeFormat = Intl.DateTimeFormat;
  vi.spyOn(Intl, "DateTimeFormat").mockImplementation(function (
    locales?: Intl.LocalesArgument,
    options?: Intl.DateTimeFormatOptions,
  ) {
    return new RealDateTimeFormat(locales ?? "en-US", {
      timeZone,
      ...options,
    });
  } as typeof Intl.DateTimeFormat);
}

afterEach(() => vi.restoreAllMocks());

describe("getBrowserTimezone", () => {
  it("reports the zone the browser resolves", () => {
    browserIn("America/New_York");
    expect(getBrowserTimezone()).toBe("America/New_York");
  });

  it("falls back to UTC when Intl throws", () => {
    vi.spyOn(Intl, "DateTimeFormat").mockImplementation(() => {
      throw new Error("no Intl here");
    });
    expect(getBrowserTimezone()).toBe("UTC");
  });
});

describe("LocalDate", () => {
  it("prints the date in the browser's zone, not UTC", () => {
    browserIn("America/New_York");
    render(<LocalDate date={instant} />);
    expect(screen.getByText("Sep 1, 2026")).toBeInTheDocument();
  });

  it("follows the zone east of UTC as well", () => {
    browserIn("Asia/Tokyo");
    render(<LocalDate date={instant} />);
    expect(screen.getByText("Sep 2, 2026")).toBeInTheDocument();
  });

  it("adds a 24-hour time and the zone's abbreviation with includeTime", () => {
    browserIn("America/New_York");
    render(<LocalDate date={instant} includeTime />);
    expect(screen.getByText("Sep 1, 2026 at 23:30 EDT")).toBeInTheDocument();
  });

  it("renders a single span, as before", () => {
    browserIn("UTC");
    const { container } = render(<LocalDate date={instant} />);
    expect(container.innerHTML).toBe("<span>Sep 2, 2026</span>");
  });

  it("prints exactly what the formatters give for the browser's zone", () => {
    browserIn("Europe/London");
    const { container, rerender } = render(<LocalDate date={instant} />);
    expect(container.textContent).toBe(formatDate(instant, "Europe/London"));
    rerender(<LocalDate date={instant} includeTime />);
    expect(container.textContent).toBe(
      formatDateTime(instant, "Europe/London"),
    );
  });
});

describe("the formatters' default", () => {
  it("is UTC when no zone is passed", () => {
    expect(formatDate(instant)).toBe(formatDate(instant, "UTC"));
    expect(formatDateTime(instant)).toBe(formatDateTime(instant, "UTC"));
  });
});
