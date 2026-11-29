/**
 * Dates at the API boundary.
 *
 * The old app handed components real `Date` objects (React serialised them
 * across the server/client boundary), and components call `Date` methods on
 * fetched rows and compare them with `<`. A JSON API returns strings. So
 * every response is revived HERE, once, by the client (`request` in
 * ./client.ts calls `reviveDates` on every JSON body), and nothing above the
 * client ever sees a timestamp as a string. Do not parse dates in hooks,
 * pages or components; do not add a second conversion anywhere.
 *
 * Requests need nothing: `JSON.stringify` writes a `Date` as an RFC 3339 UTC
 * string, which is what the API accepts (API.md §1.7).
 *
 * How a timestamp is recognised: by its member name AND its shape. Every
 * datetime member in API.md §3 is named `*_at` or `*_date`, plus the two
 * listed in EXTRA_DATE_KEYS. Requiring the name as well as the shape means a
 * prop whose text happens to be a timestamp stays a string. A new datetime
 * member that follows neither convention must be added to EXTRA_DATE_KEYS
 * (and when the type generator exists, it should emit this list).
 */

/** Datetime members whose names do not end in `_at` or `_date`. */
const EXTRA_DATE_KEYS: ReadonlySet<string> = new Set([
  "as_of", // AdminStats
  "start", // PeriodCount
]);

// What Go's time.RFC3339Nano writes for a UTC time (API.md §1.7), and any
// other RFC 3339 offset for good measure.
const RFC3339 =
  /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,9})?(Z|[+-]\d{2}:\d{2})$/;

export function isDateKey(key: string): boolean {
  return key.endsWith("_at") || key.endsWith("_date") || EXTRA_DATE_KEYS.has(key);
}

/** One RFC 3339 string to a `Date`. Throws on anything else. */
export function parseApiDate(value: string): Date {
  if (!RFC3339.test(value)) {
    throw new Error(`Not an RFC 3339 date-time: ${value}`);
  }
  // JavaScript dates hold milliseconds; Go may send up to nanoseconds. The
  // extra digits are cut rather than left to each engine's parser.
  const date = new Date(value.replace(/(\.\d{3})\d+/, "$1"));
  if (Number.isNaN(date.getTime())) {
    throw new Error(`Not an RFC 3339 date-time: ${value}`);
  }
  return date;
}

/**
 * Walks a decoded JSON value and replaces every timestamp member with a
 * `Date`, in place. Returns the same value, typed as the caller expects it
 * (the types in types.gen.ts already say `Date`).
 */
export function reviveDates<T>(value: T): T {
  walk(value);
  return value;
}

function walk(node: unknown): void {
  if (Array.isArray(node)) {
    for (const item of node) walk(item);
    return;
  }
  if (node === null || typeof node !== "object") return;
  const record = node as Record<string, unknown>;
  for (const key of Object.keys(record)) {
    const member = record[key];
    if (typeof member === "string") {
      if (isDateKey(key) && RFC3339.test(member)) {
        record[key] = parseApiDate(member);
      }
    } else {
      walk(member);
    }
  }
}
