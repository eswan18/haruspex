import { http, HttpResponse, type HttpHandler } from "msw";

import type {
  AppConfig,
  CompetitionWithRole,
  VUser,
} from "@/api/types.gen";

import { competitionList, config as defaultConfig, meFor, users } from "./fixtures";
import { announcementsHandlers } from "./announcements";
import { benchmarksHandlers } from "./benchmarks";
import { categoriesHandlers } from "./categories";
import { competitionMembersHandlers } from "./competition-members";
import { competitionsHandlers } from "./competitions";
import { featureFlagsHandlers } from "./feature-flags";
import { forecastsHandlers } from "./forecasts";
import { apiError, apiPath, noContent } from "./http";
import { notificationPreferencesHandlers } from "./notification-preferences";
import { propsHandlers } from "./props";
import { resolutionsHandlers } from "./resolutions";
import { scoresHandlers } from "./scores";
import { suggestedPropsHandlers } from "./suggested-props";
import { unsubscribeHandlers } from "./unsubscribe";
import { usersHandlers } from "./users";

export { apiError, apiPath, failEndpoint, noContent } from "./http";

/*
 * The mock API: MSW request handlers for `/api/v1`, for component tests now
 * and Storybook later.
 *
 * How to extend it (later tasks):
 *   - One exported factory per resource, in a file beside this one
 *     (`mocks/props.ts`, `mocks/forecasts.ts`, ...), each returning
 *     `HttpHandler[]` and taking the data it should serve. Build paths with
 *     `apiPath`, failures with `apiError`.
 *   - Add the factory's default call to `defaultHandlers` below, so every
 *     test starts from a mock API that answers every endpoint a page calls.
 *   - A test that needs a different world passes its own handlers to
 *     `server.use(...)` (or to `renderApp({ handlers })`); those win over the
 *     defaults for that test only.
 *
 * Nothing here imports from `msw/node` or `msw/browser`: the same handlers
 * serve the Node server in `./server.ts` and a browser worker.
 */

export interface SessionOptions {
  /** Who is signed in; `null` for nobody. Default: an ordinary member. */
  user?: VUser | null;
  /** Whether the real user is an admin viewing as `user`. */
  impersonating?: boolean;
  /** Flags that are on for the reader (E40). Default: none. */
  flags?: Record<string, boolean>;
  /** What E1 returns. Default: the three fixture competitions. */
  competitions?: CompetitionWithRole[];
  config?: AppConfig;
}

/**
 * Everything the shell calls: `/me`, `/config`, the reader's feature flags,
 * the competitions list for the navbar, sign-out and impersonation.
 */
export function sessionHandlers(options: SessionOptions = {}): HttpHandler[] {
  const user = options.user === undefined ? users.member : options.user;
  const flags = options.flags ?? {};
  // An anonymous caller only ever sees public competitions (E1).
  const visible = (options.competitions ?? competitionList).filter(
    (competition) => user !== null || !competition.is_private,
  );

  return [
    http.get(apiPath("/me"), () =>
      HttpResponse.json(meFor(user, options.impersonating ?? false)),
    ),
    http.get(apiPath("/config"), () =>
      HttpResponse.json(options.config ?? defaultConfig),
    ),
    http.get(apiPath("/me/feature-flags/:name"), ({ params }) => {
      if (user === null) return apiError(401, "UNAUTHORIZED", "Unauthorized");
      return HttpResponse.json({ enabled: flags[String(params.name)] ?? false });
    }),
    http.get(apiPath("/competitions"), () => HttpResponse.json(visible)),
    http.post(apiPath("/session/renew"), () => noContent()),
    http.post(apiPath("/logout"), () => noContent()),
    http.post(apiPath("/impersonation"), () => noContent()),
    http.delete(apiPath("/impersonation"), () => noContent()),
  ];
}

/**
 * The world a test starts in: an ordinary member, signed in, with a non-empty
 * answer for every endpoint. Writes answer success. `sessionHandlers` comes
 * first, so its E1 and E40 win over the same routes in the others.
 */
export const defaultHandlers: HttpHandler[] = [
  ...sessionHandlers(),
  ...competitionsHandlers(),
  ...competitionMembersHandlers(),
  ...propsHandlers(),
  ...forecastsHandlers(),
  ...resolutionsHandlers(),
  ...categoriesHandlers(),
  ...benchmarksHandlers(),
  ...usersHandlers(),
  ...suggestedPropsHandlers(),
  ...featureFlagsHandlers(),
  ...notificationPreferencesHandlers(),
  ...scoresHandlers(),
  ...announcementsHandlers(),
  ...unsubscribeHandlers(),
];
