import { describe, expect, it } from "vitest";

import {
  forecastList,
  forecastWithOptions,
  forecasts,
  propWithUserForecast,
  props,
} from "@/mocks/builders";
import { failEndpoint } from "@/mocks/handlers";
import { server } from "@/mocks/server";

import { keys } from "../keys";
import {
  createForecast,
  createForecastInvalidates,
  saveChoiceForecast,
  saveChoiceForecastInvalidates,
  updateForecast,
  updateForecastInvalidates,
  useForecasts,
  usePropsWithUserForecasts,
  useRecentlyResolvedForecasts,
  useUnforecastedProps,
} from "./forecasts";
import { failure, queryError, renderIdle, runQuery, serve } from "./test-utils";

describe("forecast reads", () => {
  it("E20 GETs /forecasts and revives every date", async () => {
    const calls = serve("get", "/forecasts", forecastList);
    const result = await runQuery(() => useForecasts({ user_id: 2 }));
    expect(calls).toMatchObject([{ method: "GET", path: "/forecasts", search: "?user_id=2" }]);
    const scored = result.data?.find((f) => f.forecast_id === forecasts.scored.forecast_id);
    expect(scored?.forecast_created_at).toBeInstanceOf(Date);
    expect(scored?.forecast_updated_at).toBeInstanceOf(Date);
    expect(scored?.resolution_created_at).toBeInstanceOf(Date);
    expect(scored?.resolution_updated_at).toBeInstanceOf(Date);
    expect(result.data?.[0]?.resolution_updated_at).toBeNull();
  });

  it("E20 writes every filter, repeating resolution and keeping null", async () => {
    const calls = serve("get", "/forecasts", []);
    await runQuery(() =>
      useForecasts({
        user_id: 2,
        competition_id: null,
        prop_id: 11,
        resolution: [true, false, null],
        sort: "forecast_created_at",
        order: "desc",
      }),
    );
    expect(calls[0]?.search).toBe(
      "?user_id=2&competition_id=null&prop_id=11&resolution=true&resolution=false&resolution=null&sort=forecast_created_at&order=desc",
    );
  });

  it("E20 surfaces the envelope", async () => {
    server.use(
      failEndpoint("get", "/forecasts", 500, "DATABASE_ERROR", "Failed to retrieve forecasts"),
    );
    const error = queryError(await runQuery(() => useForecasts({ prop_id: 1 })));
    expect(error).toMatchObject({ code: "DATABASE_ERROR", message: "Failed to retrieve forecasts" });
  });

  it("E24 GETs unforecasted props with the required user_id", async () => {
    const calls = serve("get", "/competitions/1/unforecasted-props", [props.open]);
    const result = await runQuery(() => useUnforecastedProps(1, 2));
    expect(calls).toMatchObject([
      { method: "GET", path: "/competitions/1/unforecasted-props", search: "?user_id=2" },
    ]);
    expect(result.data?.[0]?.competition_forecasts_close_date).toBeInstanceOf(Date);
  });

  it("E24 waits for both ids", () => {
    expect(renderIdle(() => useUnforecastedProps(1, undefined)).current.fetchStatus).toBe("idle");
    expect(renderIdle(() => useUnforecastedProps(undefined, 2)).current.fetchStatus).toBe("idle");
  });

  it("E25 GETs props with forecasts for a competition", async () => {
    const row = propWithUserForecast({ ...props.open, user_forecast: 0.4, user_forecast_id: 21 });
    const calls = serve("get", "/props/with-forecasts", [row]);
    const result = await runQuery(() => usePropsWithUserForecasts(2, 1));
    expect(calls).toMatchObject([
      { method: "GET", path: "/props/with-forecasts", search: "?user_id=2&competition_id=1" },
    ]);
    expect(result.data?.[0]?.competition_forecasts_close_date).toBeInstanceOf(Date);
    expect(result.data?.[0]?.user_forecast).toBe(0.4);
  });

  it("E25 asks for the user's personal props with a null competition", async () => {
    const calls = serve("get", "/props/with-forecasts", []);
    await runQuery(() => usePropsWithUserForecasts(2, null));
    expect(calls[0]?.search).toBe("?user_id=2&competition_id=null");
  });

  it("E25 waits until the competition is known", () => {
    expect(renderIdle(() => usePropsWithUserForecasts(2, undefined)).current.fetchStatus).toBe(
      "idle",
    );
  });

  it("E26 GETs recently resolved forecasts with the default limit of 3", async () => {
    const calls = serve("get", "/forecasts/recently-resolved", [
      forecastWithOptions({ ...forecasts.scored }),
    ]);
    const result = await runQuery(() => useRecentlyResolvedForecasts(2));
    expect(calls).toMatchObject([
      { method: "GET", path: "/forecasts/recently-resolved", search: "?user_id=2&limit=3" },
    ]);
    expect(result.data?.[0]?.resolution_updated_at).toBeInstanceOf(Date);
  });

  it("E26 passes a given limit", async () => {
    const calls = serve("get", "/forecasts/recently-resolved", []);
    await runQuery(() => useRecentlyResolvedForecasts(2, 4));
    expect(calls[0]?.search).toBe("?user_id=2&limit=4");
  });
});

describe("forecast writes", () => {
  it("E21 POSTs the forecast and returns the id", async () => {
    const calls = serve("post", "/forecasts", { id: 77 });
    const result = await createForecast({ prop_id: 11, forecast: 0.35 });
    expect(result).toEqual({ id: 77 });
    expect(calls).toMatchObject([
      { method: "POST", path: "/forecasts", body: { prop_id: 11, forecast: 0.35 } },
    ]);
  });

  it("E21 surfaces the deadline refusal", async () => {
    server.use(
      failEndpoint("post", "/forecasts", 400, "VALIDATION_ERROR", "Cannot create forecasts past the due date"),
    );
    const error = await failure(() => createForecast({ prop_id: 11, forecast: 0.5 }));
    expect(error).toMatchObject({
      status: 400,
      code: "VALIDATION_ERROR",
      message: "Cannot create forecasts past the due date",
    });
  });

  it("E22 PATCHes /forecasts/{id} with exactly { forecast }", async () => {
    const calls = serve("patch", "/forecasts/21");
    await updateForecast({ id: 21, update: { forecast: 0.8 } });
    expect(calls).toMatchObject([
      { method: "PATCH", path: "/forecasts/21", body: { forecast: 0.8 } },
    ]);
    expect(Object.keys(calls[0]?.body as object)).toEqual(["forecast"]);
  });

  it("E23 PUTs the probabilities and returns the id", async () => {
    const calls = serve("put", "/props/13/choice-forecast", { id: 78 });
    const result = await saveChoiceForecast({
      prop_id: 13,
      save: {
        probabilities: [
          { option_id: 101, probability: 0.5 },
          { option_id: 102, probability: 0.5 },
        ],
      },
    });
    expect(result).toEqual({ id: 78 });
    expect(calls).toMatchObject([
      {
        method: "PUT",
        path: "/props/13/choice-forecast",
        body: {
          probabilities: [
            { option_id: 101, probability: 0.5 },
            { option_id: 102, probability: 0.5 },
          ],
        },
      },
    ]);
  });

  it("E23 surfaces the joined validator message", async () => {
    server.use(
      failEndpoint(
        "put",
        "/props/13/choice-forecast",
        400,
        "VALIDATION_ERROR",
        "Probabilities for a pick-one prop must sum to 100%",
      ),
    );
    const error = await failure(() => saveChoiceForecast({ prop_id: 13, save: { probabilities: [] } }));
    expect(error.message).toBe("Probabilities for a pick-one prop must sum to 100%");
    expect(error.fields).toBeUndefined();
  });

  it("invalidate forecasts, props and competitions", () => {
    for (const list of [
      createForecastInvalidates,
      updateForecastInvalidates,
      saveChoiceForecastInvalidates,
    ]) {
      expect(list).toContainEqual(keys.forecasts.all);
      expect(list).toContainEqual(keys.props.all);
      expect(list).toContainEqual(keys.competitions.all);
    }
    expect(createForecastInvalidates).toContainEqual(keys.stats.all);
  });
});
