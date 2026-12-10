import { describe, expect, it } from "vitest";
import { buildViewData } from "./build-view-data";
import type { CompetitionScore } from "@/api/types.gen";
import type { Competition, PropWithUserForecast } from "@/api/types.gen";

const NOW = new Date("2026-09-02T12:00:00Z");
const day = (n: number) => new Date(NOW.getTime() + n * 86_400_000);

function competition(over: Partial<Competition> = {}): Competition {
  return {
    id: 6,
    name: "2026 Open",
    is_private: false,
    forecasts_open_date: day(-100),
    forecasts_close_date: day(30),
    end_date: day(120),
    created_at: day(-200),
    updated_at: day(-200),
    ...over,
  } as Competition;
}

let nextPropId = 1;
function prop(over: Partial<PropWithUserForecast> = {}): PropWithUserForecast {
  return {
    prop_id: nextPropId++,
    prop_text: "A prop",
    prop_forecasts_due_date: null,
    competition_forecasts_close_date: day(30),
    competition_is_private: false,
    resolution_id: null,
    user_forecast_id: null,
    ...over,
  } as PropWithUserForecast;
}

function scores(over: Partial<CompetitionScore> = {}): CompetitionScore {
  return {
    overall_scores: [],
    category_scores: [],
    incomplete_user_ids: [],
    ...over,
  };
}

const build = (args: Partial<Parameters<typeof buildViewData>[0]> = {}) =>
  buildViewData({
    competition: competition(),
    props: [],
    scores: scores(),
    currentUserId: 9,
    now: NOW,
    ...args,
  });

describe("buildViewData", () => {
  describe("partitioning props", () => {
    it("counts a prop past its close date and unresolved as awaiting a result", () => {
      const data = build({
        props: [prop({ competition_forecasts_close_date: day(-1) })],
      });
      expect(data.counts).toMatchObject({
        open: 0,
        unresolved: 1,
        resolved: 0,
      });
    });

    it("counts a resolved prop as resolved even though its date has passed", () => {
      const data = build({
        props: [
          prop({ competition_forecasts_close_date: day(-1), resolution_id: 3 }),
        ],
      });
      expect(data.counts).toMatchObject({
        open: 0,
        unresolved: 0,
        resolved: 1,
      });
    });

    it("counts a prop resolved before its deadline as resolved, not open", () => {
      const data = build({
        props: [
          prop({ competition_forecasts_close_date: day(5), resolution_id: 3 }),
        ],
      });
      expect(data.counts).toMatchObject({
        open: 0,
        unresolved: 0,
        resolved: 1,
      });
      expect(data.counts.toForecast).toBe(0);
    });

    it("counts a voided prop as resolved, not open, before its deadline", () => {
      const data = build({
        props: [
          prop({
            competition_forecasts_close_date: day(5),
            resolution_id: 3,
            resolution_voided: true,
          }),
        ],
      });
      expect(data.counts).toMatchObject({ open: 0, resolved: 1 });
      expect(data.counts.toForecast).toBe(0);
    });

    it("treats a prop with no deadline as open", () => {
      const data = build({
        props: [prop({ competition_forecasts_close_date: null })],
      });
      expect(data.counts.open).toBe(1);
    });

    it("uses per-prop dates for a private competition, not competition dates", () => {
      // The competition-level date is still in the future, but the prop's own
      // deadline has passed -- private competitions run off the latter.
      const data = build({
        competition: competition({ is_private: true }),
        props: [
          prop({
            prop_forecasts_due_date: day(-1),
            competition_forecasts_close_date: day(30),
          }),
        ],
      });
      expect(data.counts).toMatchObject({ open: 0, unresolved: 1 });
    });
  });

  describe("what the viewer owes", () => {
    it("counts only open props the viewer has not forecasted", () => {
      const data = build({
        props: [
          prop({ prop_text: "owed" }),
          prop({ prop_text: "already done", user_forecast_id: 42 }),
          prop({
            prop_text: "closed",
            competition_forecasts_close_date: day(-1),
          }),
        ],
      });
      expect(data.counts.toForecast).toBe(1);
    });

    it("selects the soonest outstanding deadline, skipping undated and forecasted props", () => {
      const data = build({
        props: [
          prop({
            user_forecast_id: 7,
            competition_forecasts_close_date: day(1),
          }),
          prop({
            prop_text: "later",
            competition_forecasts_close_date: day(20),
          }),
          prop({
            prop_text: "undated",
            competition_forecasts_close_date: null,
          }),
          prop({
            prop_text: "sooner",
            competition_forecasts_close_date: day(2),
          }),
        ],
      });
      expect(data.nextDeadline).toEqual(day(2));
    });

    it("uses the soonest owed prop's own deadline in a private competition", () => {
      const data = build({
        competition: competition({ is_private: true }),
        props: [
          prop({ prop_forecasts_due_date: day(1), user_forecast_id: 42 }),
          prop({ prop_forecasts_due_date: null }),
          prop({ prop_forecasts_due_date: day(3) }),
        ],
      });
      expect(data.counts.toForecast).toBe(2);
      expect(data.nextDeadline).toEqual(day(3));
    });
  });

  describe("standings", () => {
    const overall_scores = [
      { user_id: 1, user_name: "Best", score: 0.1 },
      { user_id: 9, user_name: "Viewer", score: 0.3 },
      { user_id: 2, user_name: "Worst", score: 0.5 },
    ];

    it("ranks the viewer with the same best-first order as the standings page", () => {
      const data = build({ scores: scores({ overall_scores }) });
      expect(data.you).toEqual({ rank: 2, score: 0.3 });
      expect(data.rankedCount).toBe(3);
    });

    it("ranks the viewer among complete forecasters only", () => {
      // "Best" has a partial forecast set, so their score isn't comparable and
      // they must not push the viewer down a place.
      const data = build({
        scores: scores({ overall_scores, incomplete_user_ids: [1] }),
      });
      expect(data.you).toEqual({ rank: 1, score: 0.3 });
      expect(data.rankedCount).toBe(2);
    });

    it("uses the leaderboard’s stable order when two complete readers have equal scores", () => {
      const tied = [
        { user_id: 1, user_name: "First", score: 0.1 },
        { user_id: 9, user_name: "Viewer", score: 0.1 },
      ];
      const data = build({ scores: scores({ overall_scores: tied }) });
      expect(data.you).toEqual({ rank: 2, score: 0.1 });
    });

    it("reports no standing for a viewer who isn't scored", () => {
      const data = build({
        scores: scores({ overall_scores }),
        currentUserId: 999,
      });
      expect(data.you).toBeNull();
    });

    it("retains an incomplete reader’s score and leaves their rank empty", () => {
      const data = build({
        scores: scores({ overall_scores, incomplete_user_ids: [9] }),
      });
      expect(data.you).toEqual({ rank: null, score: 0.3 });
    });
  });

  describe("season state", () => {
    it("is scoring, not final, once forecasting shuts but results are pending", () => {
      const data = build({
        competition: competition({
          forecasts_close_date: day(-1),
          end_date: day(30),
        }),
      });
      expect(data.state).toBe("scoring");
    });

    it("is final past the end date", () => {
      const data = build({
        competition: competition({
          forecasts_close_date: day(-30),
          end_date: day(-1),
        }),
      });
      expect(data.state).toBe("final");
    });

    it("treats a private competition's null dates as live", () => {
      const data = build({
        competition: competition({
          is_private: true,
          forecasts_open_date: null,
          forecasts_close_date: null,
          end_date: null,
        }),
      });
      expect(data.state).toBe("open");
    });
  });
});
