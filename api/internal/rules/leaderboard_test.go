package rules

import "testing"

func leaderboardUsers() []ForecasterScore {
	return []ForecasterScore{
		{UserID: 1, UserName: "Avery", Score: 0.12},
		{UserID: 2, UserName: "Jordan", Score: 0.31},
		{UserID: 3, UserName: "Sam", Score: 0.2},
		{UserID: 4, UserName: "Taylor", Score: 0.05},
	}
}

func rankedNames(ranked []RankedForecaster) []string {
	names := make([]string, len(ranked))
	for i, r := range ranked {
		names[i] = r.UserName
	}
	return names
}

// Ported from lib/leaderboard.test.ts.
func TestRankForecasters(t *testing.T) {
	tests := []struct {
		name           string
		scores         []ForecasterScore
		incomplete     []int64
		currentUserID  *int64
		showIncomplete bool
		wantNames      []string
		wantCurrent    []string
		wantIncomplete []string
	}{
		{name: "sorts ascending by score, since lower Brier is better",
			scores: leaderboardUsers(), showIncomplete: true,
			wantNames: []string{"Taylor", "Avery", "Sam", "Jordan"}},
		{name: "drops incomplete forecasters when showIncomplete is false",
			scores: leaderboardUsers(), incomplete: []int64{4, 2},
			wantNames: []string{"Avery", "Sam"}},
		{name: "renumbers ranks over the visible set so there are no gaps",
			scores: leaderboardUsers(), incomplete: []int64{4},
			wantNames: []string{"Avery", "Sam", "Jordan"}},
		{name: "keeps incomplete forecasters, flagged, when showIncomplete is true",
			scores: leaderboardUsers(), incomplete: []int64{4}, showIncomplete: true,
			wantNames:      []string{"Taylor", "Avery", "Sam", "Jordan"},
			wantIncomplete: []string{"Taylor"}},
		{name: "marks the current user",
			scores: leaderboardUsers(), currentUserID: ptr(int64(3)), showIncomplete: true,
			wantNames:   []string{"Taylor", "Avery", "Sam", "Jordan"},
			wantCurrent: []string{"Sam"}},
		{name: "hides the current user like anyone else when they are incomplete",
			scores: leaderboardUsers(), incomplete: []int64{3}, currentUserID: ptr(int64(3)),
			wantNames: []string{"Taylor", "Avery", "Jordan"}},
		{name: "returns an empty list when every forecaster is incomplete",
			scores: leaderboardUsers(), incomplete: []int64{1, 2, 3, 4}, currentUserID: ptr(int64(1)),
			wantNames: []string{}},
		{name: "handles an empty score list",
			scores: nil, currentUserID: ptr(int64(1)),
			wantNames: []string{}},
		{name: "ignores incomplete ids that have no score row",
			scores: leaderboardUsers(), incomplete: []int64{999},
			wantNames: []string{"Taylor", "Avery", "Sam", "Jordan"}},
		// Not in the old suite: how ties come out.
		{name: "gives tied scores consecutive ranks in input order",
			scores: []ForecasterScore{
				{UserID: 1, UserName: "Zed", Score: 0.2},
				{UserID: 2, UserName: "Amy", Score: 0.2},
				{UserID: 3, UserName: "Best", Score: 0.1},
				{UserID: 4, UserName: "Mid", Score: 0.2},
			},
			showIncomplete: true,
			wantNames:      []string{"Best", "Zed", "Amy", "Mid"}},
		{name: "keeps tied scores in input order when the input is reversed",
			scores: []ForecasterScore{
				{UserID: 4, UserName: "Mid", Score: 0.2},
				{UserID: 3, UserName: "Best", Score: 0.1},
				{UserID: 2, UserName: "Amy", Score: 0.2},
				{UserID: 1, UserName: "Zed", Score: 0.2},
			},
			showIncomplete: true,
			wantNames:      []string{"Best", "Mid", "Amy", "Zed"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ranked := RankForecasters(tt.scores, tt.incomplete, tt.currentUserID, tt.showIncomplete)
			if ranked == nil {
				t.Fatal("result is nil; want an empty, non-nil list")
			}
			if got := rankedNames(ranked); !sameStrings(got, tt.wantNames) {
				t.Errorf("names = %q, want %q", got, tt.wantNames)
			}
			var current, incomplete []string
			for i, r := range ranked {
				if r.Rank != i+1 {
					t.Errorf("rank of %s = %d, want %d", r.UserName, r.Rank, i+1)
				}
				if r.IsCurrentUser {
					current = append(current, r.UserName)
				}
				if r.IsIncomplete {
					incomplete = append(incomplete, r.UserName)
				}
			}
			if !sameStrings(current, tt.wantCurrent) {
				t.Errorf("current user = %q, want %q", current, tt.wantCurrent)
			}
			if !sameStrings(incomplete, tt.wantIncomplete) {
				t.Errorf("incomplete = %q, want %q", incomplete, tt.wantIncomplete)
			}
		})
	}

	t.Run("does not mutate the input array", func(t *testing.T) {
		input := leaderboardUsers()
		RankForecasters(input, nil, nil, true)
		for i, want := range leaderboardUsers() {
			if input[i] != want {
				t.Errorf("input[%d] = %+v, want %+v", i, input[i], want)
			}
		}
	})
}

func TestIncompleteUserIDs(t *testing.T) {
	tests := []struct {
		name   string
		scored []int64
		counts map[int64]int64
		total  int64
		want   []int64
	}{
		{"everyone forecast every prop", []int64{1, 2}, map[int64]int64{1: 3, 2: 3}, 3, []int64{}},
		{"one short is incomplete", []int64{1, 2}, map[int64]int64{1: 3, 2: 2}, 3, []int64{2}},
		{"keeps the order of the score rows", []int64{5, 1, 3}, map[int64]int64{5: 0, 1: 9, 3: 1}, 2, []int64{5, 3}},
		{"a scored user with no count is incomplete", []int64{1}, map[int64]int64{}, 1, []int64{1}},
		{"a count with no score row is ignored", []int64{1}, map[int64]int64{1: 2, 7: 0}, 2, []int64{}},
		{"more than the total still counts as complete", []int64{1}, map[int64]int64{1: 4}, 3, []int64{}},
		{"with no props left everyone counted is complete", []int64{1}, map[int64]int64{1: 0}, 0, []int64{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IncompleteUserIDs(tt.scored, tt.counts, tt.total)
			if len(got) != len(tt.want) {
				t.Fatalf("IncompleteUserIDs = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("IncompleteUserIDs = %v, want %v", got, tt.want)
				}
			}
		})
	}
}
