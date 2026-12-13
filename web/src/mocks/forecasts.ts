import { http, HttpResponse, type HttpHandler } from "msw";

import type {
  ForecastWithOptions,
  PropWithUserForecast,
  VForecast,
  VProp,
} from "@/api/types.gen";

import {
  forecastList,
  forecastWithOptions,
  forecasts as forecastFixtures,
  propList,
  propWithUserForecast,
  props as propFixtures,
} from "./builders";
import { forecastsHeldBack } from "../lib/held-back";
import { users } from "./fixtures";
import { withoutHeldBackAverages, type MockReader } from "./held-back";
import { apiError, apiPath, noContent } from "./http";

/** An E23 item the server accepts the shape of: both members, numbers. */
function isOptionProbability(item: unknown): boolean {
  if (typeof item !== "object" || item === null) return false;
  const { option_id, probability } = item as Record<string, unknown>;
  return typeof option_id === "number" && typeof probability === "number";
}

export interface ForecastsHandlerOptions {
  /**
   * Who is asking, as in `sessionHandlers`: what E20 and E25 hold back while a
   * prop is open depends on it. Default: the ordinary member.
   */
  user?: MockReader;
  /** E20's rows before filtering. */
  list?: VForecast[];
  /** E24's body. Default: the open fixture prop. */
  unforecasted?: VProp[];
  /** E25's body. Default: every fixture prop, the open one forecasted by the user. */
  withForecasts?: PropWithUserForecast[];
  /** E26's rows before `limit`. */
  recentlyResolved?: ForecastWithOptions[];
  /** The id E21 and E23 answer with. */
  createdId?: number;
}

const defaultWithForecasts: PropWithUserForecast[] = propList.map((p) =>
  propWithUserForecast({
    ...p,
    ...(p.prop_id === propFixtures.open.prop_id
      ? {
          user_forecast: forecastFixtures.open.forecast,
          user_forecast_id: forecastFixtures.open.forecast_id,
        }
      : {}),
  }),
);

/** E26's largest `limit`, the server's `ops.MaxRecentlyResolvedLimit`. */
const maxRecentlyResolvedLimit = 100;

/**
 * E20-E26. E20 filters on `user_id`, `competition_id` (`null` literal
 * honoured) and `prop_id`, and refuses a request with none of the three; E26
 * honours `limit` (default 3) and refuses one that is not an integer from 1 to
 * 100; both as the server does. Other filters are not applied. On a prop
 * still open E20 sends only the reader's own forecasts, and E25 no average.
 */
export function forecastsHandlers(
  options: ForecastsHandlerOptions = {},
): HttpHandler[] {
  const list = options.list ?? forecastList;
  const reader = options.user ?? users.member;
  const recently =
    options.recentlyResolved ?? [
      forecastWithOptions({ ...forecastFixtures.scored }),
    ];
  return [
    http.get(apiPath("/forecasts"), ({ request }) => {
      const sp = new URL(request.url).searchParams;
      const userId = sp.get("user_id");
      const competitionId = sp.get("competition_id");
      const propId = sp.get("prop_id");
      if (userId === null && competitionId === null && propId === null) {
        return apiError(400, "VALIDATION_ERROR", "Invalid request parameters");
      }
      return HttpResponse.json(
        list.filter(
          (f) =>
            (f.user_id === reader.id ||
              !forecastsHeldBack(f, reader, Date.now())) &&
            (userId === null || f.user_id === Number(userId)) &&
            (propId === null || f.prop_id === Number(propId)) &&
            (competitionId === null ||
              (competitionId === "null"
                ? f.competition_id === null
                : f.competition_id === Number(competitionId))),
        ),
      );
    }),
    http.post(apiPath("/forecasts"), () =>
      HttpResponse.json({ id: options.createdId ?? 200 }),
    ),
    http.patch(apiPath("/forecasts/:id"), () => noContent()),
    http.put(apiPath("/props/:id/choice-forecast"), async ({ request }) => {
      // The server's body rule for a nested member (API.md §1.4): an item
      // without its option id or probability, or with either null, is
      // refused, never read as 0.
      const body = (await request.json().catch(() => null)) as {
        probabilities?: unknown;
      } | null;
      if (
        Array.isArray(body?.probabilities) &&
        !body.probabilities.every(isOptionProbability)
      ) {
        return apiError(400, "VALIDATION_ERROR", "Invalid request body");
      }
      return HttpResponse.json({ id: options.createdId ?? 200 });
    }),
    http.get(apiPath("/competitions/:id/unforecasted-props"), () =>
      HttpResponse.json(options.unforecasted ?? [propFixtures.open]),
    ),
    http.get(apiPath("/props/with-forecasts"), () =>
      HttpResponse.json(
        (options.withForecasts ?? defaultWithForecasts).map((p) =>
          withoutHeldBackAverages(p, reader),
        ),
      ),
    ),
    http.get(apiPath("/forecasts/recently-resolved"), ({ request }) => {
      const limit = Number(
        new URL(request.url).searchParams.get("limit") ?? 3,
      );
      if (
        !Number.isInteger(limit) ||
        limit < 1 ||
        limit > maxRecentlyResolvedLimit
      ) {
        return apiError(400, "VALIDATION_ERROR", "Invalid request parameters");
      }
      return HttpResponse.json(recently.slice(0, limit));
    }),
  ];
}
