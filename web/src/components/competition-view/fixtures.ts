import type { CompetitionViewData } from "./types";

export const privateSeason: CompetitionViewData = {
  id: 12,
  name: "Anna & Ethan",
  isPrivate: true,
  state: "open",
  counts: { toForecast: 2, open: 5, unresolved: 1, resolved: 8 },
  you: { rank: 2, score: 0.24 },
  rankedCount: 2,
  nextDeadline: new Date("2026-09-05T12:00:00Z"),
};

export const emptyPrivateSeason: CompetitionViewData = {
  ...privateSeason,
  id: 13,
  name: "New Group",
  counts: { toForecast: 0, open: 0, unresolved: 0, resolved: 0 },
  you: null,
  rankedCount: 0,
  nextDeadline: null,
};
