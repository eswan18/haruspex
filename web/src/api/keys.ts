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
 *   - A resource is its endpoints' first path segment, so everything under
 *     `/competitions/{id}/...` (members, role, scores, unforecasted props)
 *     lives under `competitions`, and `competitions.detail(id)` is a prefix
 *     of all of that competition's reads. Likewise `/props/with-forecasts`
 *     is under `props`. Query-string parameters are the last element, as one
 *     object.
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
    /** E41 `GET /feature-flags`. */
    list: () => ["feature-flags", "list"] as const,
  },

  competitions: {
    all: ["competitions"] as const,
    /** E1 `GET /competitions`. */
    list: () => ["competitions", "list"] as const,
    /** E2 `GET /competitions/writable`. */
    writable: () => ["competitions", "writable"] as const,
    /** E3 `GET /competitions/{id}`; also a prefix of every read below. */
    detail: (id: number) => ["competitions", id] as const,
    benchmarks: (id: number, manage: boolean) => ["competitions", id, "benchmarks", { manage }] as const,
    /** E7 `GET /competitions/{id}/members`. */
    members: (id: number) => ["competitions", id, "members"] as const,
    /** E8 `GET /competitions/{id}/role`. */
    role: (id: number) => ["competitions", id, "role"] as const,
    /** E9 `GET /competitions/{id}/member-count`. */
    memberCount: (id: number) => ["competitions", id, "member-count"] as const,
    /** E10 `GET /competitions/{id}/eligible-members`. */
    eligibleMembers: (id: number) =>
      ["competitions", id, "eligible-members"] as const,
    /** E24 `GET /competitions/{id}/unforecasted-props?user_id=`. */
    unforecastedProps: (id: number, userId: number) =>
      ["competitions", id, "unforecasted-props", { user_id: userId }] as const,
    /** Prefix of E46 and E47 for one competition. */
    scoresAll: (id: number) => ["competitions", id, "scores"] as const,
    /** E46 `GET /competitions/{id}/scores?exclude_incomplete=`. */
    scores: (id: number, filters: { exclude_incomplete: boolean }) =>
      ["competitions", id, "scores", filters] as const,
    /** E47 `GET /competitions/{id}/scores/users/{user_id}`. */
    scoreBreakdown: (id: number, userId: number) =>
      ["competitions", id, "scores", "users", userId] as const,
  },

  props: {
    all: ["props"] as const,
    /** E14 `GET /props`; `filters` as the hook normalises them. */
    list: (filters: object) => ["props", "list", filters] as const,
    /** E15 `GET /props/{id}`. */
    detail: (id: number) => ["props", id] as const,
    /** E25 `GET /props/with-forecasts`. */
    withForecasts: (filters: {
      user_id: number;
      competition_id: number | null;
    }) => ["props", "with-forecasts", filters] as const,
  },

  forecasts: {
    all: ["forecasts"] as const,
    /** E20 `GET /forecasts`; `filters` as the hook normalises them. */
    list: (filters: object) => ["forecasts", "list", filters] as const,
    /** E26 `GET /forecasts/recently-resolved`. */
    recentlyResolved: (filters: { user_id: number; limit: number }) =>
      ["forecasts", "recently-resolved", filters] as const,
  },

  categories: {
    all: ["categories"] as const,
    /** E30 `GET /categories`. */
    list: () => ["categories", "list"] as const,
  },

  users: {
    all: ["users"] as const,
    /** E31 `GET /users`; `filters` is `{ sort?, order? }`. */
    list: (filters: object) => ["users", "list", filters] as const,
    /** E32 `GET /users/{id}`. */
    detail: (id: number) => ["users", id] as const,
  },

  stats: {
    all: ["stats"] as const,
    /** E35 `GET /stats`. */
    admin: () => ["stats", "admin"] as const,
  },

  suggestedProps: {
    all: ["suggested-props"] as const,
    /** E36 `GET /suggested-props`. */
    list: () => ["suggested-props", "list"] as const,
    /** E37 `GET /suggested-props/{id}`. */
    detail: (id: number) => ["suggested-props", id] as const,
  },

  notificationPreferences: {
    all: ["notification-preferences"] as const,
    /** E44 `GET /me/notification-preferences`. */
    mine: () => ["notification-preferences", "mine"] as const,
  },

  announcements: {
    all: ["announcements"] as const,
    /** E48 `GET /announcements/audience-size`. */
    audienceSize: () => ["announcements", "audience-size"] as const,
  },

  unsubscribe: {
    all: ["unsubscribe"] as const,
    /** E56 `GET /unsubscribe-preview?t=`. */
    preview: (token: string) => ["unsubscribe", "preview", token] as const,
  },
} as const;
