/**
 * The frontend's whole view of the server.
 *
 *   client.ts        fetch wrapper; throws ApiError; revives dates
 *   errors.ts        ApiError
 *   dates.ts         the one place RFC 3339 strings become Dates
 *   types.gen.ts     response and request types (generated; never by hand)
 *   keys.ts          every query key
 *   query-client.ts  the QueryClient and its defaults
 *   hooks/           one file per resource: queries and mutations
 */
export { api, request, API_BASE } from "./client";
export type { RequestOptions } from "./client";
export { ApiError, isApiError, isUnauthenticated } from "./errors";
export { keys } from "./keys";
export { createQueryClient, resetSession } from "./query-client";
export { parseApiDate, reviveDates } from "./dates";
export type * from "./types.gen";

export {
  useMe,
  useConfig,
  useLogoutMutation,
  useStartImpersonation,
  useStopImpersonation,
} from "./hooks/session";
export { useUnsubscribePreview } from "./hooks/session";
export * from "./hooks/options";
export * from "./hooks/feature-flags";
export * from "./hooks/competitions";
export * from "./hooks/competition-members";
export * from "./hooks/props";
export * from "./hooks/prop-options";
export * from "./hooks/forecasts";
export * from "./hooks/resolutions";
export * from "./hooks/categories";
export * from "./hooks/users";
export * from "./hooks/suggested-props";
export * from "./hooks/notification-preferences";
export * from "./hooks/scores";
export * from "./hooks/announcements";
