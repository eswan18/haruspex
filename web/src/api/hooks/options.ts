/** What every query hook accepts after its parameters. */
export interface QueryOptions {
  /** `false` holds the request back (a page that may not need it). Default `true`. */
  enabled?: boolean;
}

/** One value or several; the API repeats a parameter for several. */
export type OneOrMany<T> = T | readonly T[];

export function toArray<T>(value: OneOrMany<T> | undefined): T[] | undefined {
  if (value === undefined) return undefined;
  return Array.isArray(value) ? [...(value as readonly T[])] : [value as T];
}
