package rules

import "sort"

// ForecasterScore is one forecaster's overall score in a competition: the
// mean of their non-null scores. Lower is better.
type ForecasterScore struct {
	UserID   int64   `json:"userId"`
	UserName string  `json:"userName"`
	Score    float64 `json:"score"`
}

// RankedForecaster is a forecaster placed on the leaderboard.
type RankedForecaster struct {
	ForecasterScore
	Rank          int  `json:"rank"`
	IsCurrentUser bool `json:"isCurrentUser"`
	IsIncomplete  bool `json:"isIncomplete"`
}

// RankForecasters builds the leaderboard. Ported from lib/leaderboard.ts.
//
// The scores are sorted ascending (best first); then, unless showIncomplete,
// forecasters whose id is in incompleteUserIDs are dropped; then ranks 1..N
// are assigned over what remains, so the visible board never has gaps. The
// field size is the length of the result.
//
// Ties are not shared. Equal scores get consecutive ranks in the order they
// arrived in overallScores, because the old code used JavaScript's
// Array.prototype.sort, which is stable, and this uses a stable sort too. So
// the order of tied forecasters depends on the input order, which is the
// order the grouped score query returned its rows: effectively arbitrary
// unless the query orders them.
//
// The current user is hidden like anyone else when incomplete. Ids in
// incompleteUserIDs with no score row are ignored. The input is not modified,
// and the result is never nil.
func RankForecasters(overallScores []ForecasterScore, incompleteUserIDs []int64, currentUserID *int64, showIncomplete bool) []RankedForecaster {
	incomplete := make(map[int64]struct{}, len(incompleteUserIDs))
	for _, id := range incompleteUserIDs {
		incomplete[id] = struct{}{}
	}

	sorted := make([]ForecasterScore, len(overallScores))
	copy(sorted, overallScores)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Score < sorted[j].Score })

	ranked := make([]RankedForecaster, 0, len(sorted))
	for _, user := range sorted {
		_, isIncomplete := incomplete[user.UserID]
		if isIncomplete && !showIncomplete {
			continue
		}
		ranked = append(ranked, RankedForecaster{
			ForecasterScore: user,
			Rank:            len(ranked) + 1,
			IsCurrentUser:   currentUserID != nil && user.UserID == *currentUserID,
			IsIncomplete:    isIncomplete,
		})
	}
	return ranked
}

// IncompleteUserIDs decides who is "incomplete" on a leaderboard, as
// getCompetitionScores did after its queries: every forecaster who has a
// score row and whose count of distinct non-voided props forecast is less
// than the competition's count of non-voided props (resolved or not).
//
// scoredUserIDs are the user ids of the overall score rows, in row order;
// the result keeps that order, without repeats. forecastCounts maps a user to
// their count; a user with no entry is incomplete, which is what happened to
// someone whose only forecasts were on voided props.
func IncompleteUserIDs(scoredUserIDs []int64, forecastCounts map[int64]int64, totalProps int64) []int64 {
	out := []int64{}
	seen := make(map[int64]struct{}, len(scoredUserIDs))
	for _, id := range scoredUserIDs {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if count, ok := forecastCounts[id]; ok && count >= totalProps {
			continue
		}
		out = append(out, id)
	}
	return out
}
