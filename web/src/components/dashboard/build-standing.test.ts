import { describe, expect, it } from "vitest";

import { buildStanding } from "./build-standing";
import type { CompetitionScore } from "@/api/types.gen";
import type { Competition } from "@/api/types.gen";

const NOW = new Date("2024-03-05T12:00:00Z");
const day = (n: number) => new Date(NOW.getTime() + n * 86_400_000);

function competition(over: Partial<Competition> = {}): Competition {
  return {
    id: 6,
    name: "2026 Open",
    is_private: false,
    forecasts_open_date: day(-100),
    forecasts_close_date: day(30),
    end_date: day(120),
    ...over,
  } as Competition;
}

function scores(over: Partial<CompetitionScore> = {}): CompetitionScore {
  return {
    overall_scores: [],
    category_scores: [],
    incomplete_user_ids: [],
    ...over,
  };
}

const ADA = { user_id: 1, user_name: "Ada", score: 0.121 };
const BO = { user_id: 2, user_name: "Bo", score: 0.147 };
const CY = { user_id: 3, user_name: "Cy", score: 0.163 };
const DEE = { user_id: 4, user_name: "Dee", score: 0.184 };

const build = (args: Partial<Parameters<typeof buildStanding>[0]> = {}) =>
  buildStanding({
    competition: competition(),
    scores: scores(),
    currentUserId: DEE.user_id,
    now: NOW,
    ...args,
  });

describe("buildStanding", () => {
  describe("the leaders", () => {
    it("names the three best complete forecasters", () => {
      const standing = build({
        scores: scores({ overall_scores: [CY, ADA, DEE, BO] }),
      });

      expect(standing.leaders.map((l) => l.userName)).toEqual([
        "Ada",
        "Bo",
        "Cy",
      ]);
    });

    it("passes over a partial forecaster with a leading score", () => {
      const standing = build({
        scores: scores({
          overall_scores: [ADA, BO, CY, DEE],
          incomplete_user_ids: [ADA.user_id],
        }),
      });

      expect(standing.leaders.map((l) => l.userName)).toEqual([
        "Bo",
        "Cy",
        "Dee",
      ]);
    });
  });

  describe("where you stand", () => {
    it("does not count a partial forecaster ahead of you", () => {
      const standing = build({
        scores: scores({
          overall_scores: [ADA, BO, CY, DEE],
          incomplete_user_ids: [ADA.user_id, BO.user_id],
        }),
        currentUserId: DEE.user_id,
      });

      expect(standing.you).toEqual({ rank: 2, score: DEE.score });
    });

    it("leaves you unranked when your own set is partial", () => {
      const standing = build({
        scores: scores({
          overall_scores: [ADA, BO, DEE],
          incomplete_user_ids: [DEE.user_id],
        }),
        currentUserId: DEE.user_id,
      });

      expect(standing.you).toBeNull();
    });

    it("leaves you unranked when you have no score at all", () => {
      const standing = build({
        scores: scores({ overall_scores: [ADA, BO] }),
        currentUserId: DEE.user_id,
      });

      expect(standing.you).toBeNull();
    });
  });

  describe("the field", () => {
    it("counts only the forecasters you are ranked against", () => {
      const standing = build({
        scores: scores({
          overall_scores: [ADA, BO, CY, DEE],
          incomplete_user_ids: [ADA.user_id],
        }),
      });

      expect(standing.fieldSize).toBe(3);
    });
  });

  describe("the season itself", () => {
    it("carries the competition's identity through", () => {
      const standing = build({
        competition: competition({ id: 12, name: "Spring", is_private: true }),
      });

      expect(standing.id).toBe(12);
      expect(standing.name).toBe("Spring");
      expect(standing.isPrivate).toBe(true);
    });

    it("stays featured while props are still resolving", () => {
      const standing = build({
        competition: competition({
          forecasts_close_date: day(-10),
          end_date: day(30),
        }),
      });

      expect(standing.phase).toBe("scoring");
    });

    it("is final once the competition has ended", () => {
      const standing = build({
        competition: competition({
          forecasts_close_date: day(-40),
          end_date: day(-10),
        }),
      });

      expect(standing.phase).toBe("final");
    });
  });
});
