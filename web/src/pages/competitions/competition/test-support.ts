import { http, HttpResponse, type HttpHandler } from "msw";

import type { PropWithUserForecast } from "@/api/types.gen";
import {
  choiceOptions,
  forecasts as forecastFixtures,
  propWithUserForecast,
  props as propFixtures,
} from "@/mocks/builders";
import { apiPath, noContent } from "@/mocks/handlers";

/*
 * Shared by the tests of the competition pages: a few props in competition 1
 * (public, open), one of each kind, and a recorder for the writes.
 */

/** Binary, open, not yet forecast by the reader. */
export const todoBinary = propWithUserForecast({
  ...propFixtures.open,
  prop_id: 11,
  prop_text: "It will rain in Chicago on Friday",
});

/** Binary, open, the reader has said 60%. */
export const doneBinary = propWithUserForecast({
  ...propFixtures.open,
  prop_id: 15,
  prop_text: "The bridge will reopen on time",
  user_forecast: 0.6,
  user_forecast_id: forecastFixtures.open.forecast_id,
  // The mock API sends it to a site admin only, as the prop is open.
  community_average: 0.55,
});

/** Pick-one with three options, no forecast yet. */
export const oneOfProp = propWithUserForecast({
  ...propFixtures.open,
  prop_id: 41,
  prop_text: "Which colour wins the logo vote",
  prop_kind: "one_of",
  options: choiceOptions,
});

/** Pick-any with three options, no forecast yet. */
export const anyOfProp = propWithUserForecast({
  ...propFixtures.open,
  prop_id: 42,
  prop_text: "Which of these will ship this year",
  prop_kind: "any_of",
  options: choiceOptions,
});

/** Binary, resolved true. */
export const resolvedProp = propWithUserForecast({
  ...propFixtures.resolved,
  user_forecast: 0.9,
  user_forecast_id: forecastFixtures.scored.forecast_id,
});

/** Binary, past its deadline and unresolved. */
export const awaitingProp = propWithUserForecast({
  ...propFixtures.open,
  prop_id: 16,
  prop_text: "The vote passes by a wide margin",
  competition_forecasts_close_date: new Date("2021-01-01T00:00:00Z"),
  user_forecast: 0.4,
  user_forecast_id: 77,
});

/** Binary, voided. */
export const voidedProp = propWithUserForecast({
  ...propFixtures.resolved,
  prop_id: 17,
  prop_text: "The event takes place as announced",
  resolution: null,
  resolution_voided: true,
});

export const allProps: PropWithUserForecast[] = [
  todoBinary,
  doneBinary,
  oneOfProp,
  anyOfProp,
  resolvedProp,
  awaitingProp,
  voidedProp,
];

export interface Call {
  method: string;
  path: string;
  body: unknown;
  contentType: string | null;
}

/**
 * A handler for one write that records what arrives. `reply` is the body to
 * answer with (204 when absent), or a function giving the whole response.
 */
export function recorder(
  method: "post" | "put" | "patch" | "delete",
  path: string,
  reply?: unknown | (() => Response),
): { handler: HttpHandler; calls: Call[] } {
  const calls: Call[] = [];
  const handler = http[method](apiPath(path), async ({ request }) => {
    const text = await request.clone().text();
    calls.push({
      method: request.method,
      path: new URL(request.url).pathname.replace(/^\/api\/v1/, ""),
      body: text === "" ? undefined : JSON.parse(text),
      contentType: request.headers.get("content-type"),
    });
    if (typeof reply === "function") return (reply as () => Response)();
    if (reply === undefined) return noContent();
    return HttpResponse.json(reply);
  });
  return { handler, calls };
}
