import { describe, expect, it } from "vitest";

import { propWithOptions } from "@/mocks/builders";
import { users } from "@/mocks/fixtures";

import { forecastsHeldBack } from "./held-back";

const now = new Date("2026-06-01T12:00:00Z");
const past = new Date("2026-05-31T12:00:00Z");
const future = new Date("2026-06-02T12:00:00Z");

const prop = (over: Parameters<typeof propWithOptions>[0] | object = {}) =>
  propWithOptions({ prop_id: 1, competition_forecasts_close_date: future, ...over });

describe("forecastsHeldBack", () => {
  it("holds an open prop's forecasts back from everyone but a site admin", () => {
    expect(forecastsHeldBack(prop(), users.member, now)).toBe(true);
    expect(forecastsHeldBack(prop(), users.admin, now)).toBe(false);
  });

  it("lets them go at the deadline itself", () => {
    expect(forecastsHeldBack(prop({ competition_forecasts_close_date: past }), users.member, now)).toBe(false);
    expect(forecastsHeldBack(prop({ competition_forecasts_close_date: now }), users.member, now)).toBe(false);
  });

  it("lets them go when the prop is settled early: an answer, a choice prop's, or a void", () => {
    expect(forecastsHeldBack(prop({ resolution_id: 1, resolution: false }), users.member, now)).toBe(false);
    expect(forecastsHeldBack(prop({ resolution_id: 1, prop_kind: "one_of" }), users.member, now)).toBe(false);
    expect(forecastsHeldBack(prop({ resolution_id: 1, resolution_voided: true }), users.member, now)).toBe(false);
  });

  it("goes by the prop's own deadline in a private competition, and holds back with none at all", () => {
    const own = { competition_is_private: true, competition_forecasts_close_date: null };
    expect(forecastsHeldBack(prop({ ...own, prop_forecasts_due_date: past }), users.member, now)).toBe(false);
    expect(forecastsHeldBack(prop({ ...own, prop_forecasts_due_date: future }), users.member, now)).toBe(true);
    expect(forecastsHeldBack(prop({ ...own, prop_forecasts_due_date: null }), users.member, now)).toBe(true);
  });
});
