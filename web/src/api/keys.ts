/**
 * Query keys, all of them, in one place.
 *
 * Conventions:
 *   - A key is `[resource, ...identifiers, filters?]`: the resource is the
 *     first path segment of the endpoint (`"competitions"`, `"props"`,
 *     `"forecasts"`, ...), then ids in URL order, then one object of query
 *     parameters when the endpoint takes any.
 *   - Each resource has an `all` key that is a prefix of every other key for
 *     it, so `invalidateQueries({ queryKey: keys.competitions.all })` after a
 *     mutation refreshes every competition read. That is the replacement for
 *     `revalidatePath` and `router.refresh()`: a mutation hook invalidates
 *     the `all` key of each resource named on its "Invalidates" line in
 *     API.md §4.
 *   - Hooks never spell a key inline. Add the resource here first.
 *   - `me` and `config` are the shell's; session changes (sign-out,
 *     impersonation) reset everything through `resetSession`.
 */
export const keys = {
  /** E51 `GET /me`. */
  me: ["me"] as const,
  /** E55 `GET /config`. */
  config: ["config"] as const,

  featureFlags: {
    all: ["feature-flags"] as const,
    /** E40 `GET /me/feature-flags/{name}`. */
    mine: (name: string) => ["feature-flags", "mine", name] as const,
  },

  competitions: {
    all: ["competitions"] as const,
    /** E1 `GET /competitions`. */
    list: () => ["competitions", "list"] as const,
    /** E3 `GET /competitions/{id}`. */
    detail: (id: number) => ["competitions", id] as const,
  },
} as const;
