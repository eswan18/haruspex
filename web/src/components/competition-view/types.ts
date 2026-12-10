import type { SeasonState } from "@/components/competition-stamp/competition-stamp";

export interface CompetitionViewData {
  id: number;
  name: string;
  isPrivate: boolean;
  state: SeasonState;
  counts: {
    open: number;
    toForecast: number;
    unresolved: number;
    resolved: number;
  };
  /** Earliest deadline among questions this reader still needs to forecast. */
  nextDeadline: Date | null;
  rankedCount: number;
  /** A partial score is meaningful for the reader, but has no leaderboard rank. */
  you: { rank: number | null; score: number } | null;
}
