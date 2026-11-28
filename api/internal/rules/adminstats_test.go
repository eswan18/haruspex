package rules

import "testing"

// The first two rows are the figures of "reports each competition's members,
// forecasters and completeness" in lib/admin-stats.container.test.ts.
func TestBuildCompetitionStats(t *testing.T) {
	now := at(t, "2026-06-15T12:00:00Z")
	season := func(open, closes, end string) SeasonDates {
		return SeasonDates{ForecastsOpenDate: atp(t, open), ForecastsCloseDate: atp(t, closes), EndDate: atp(t, end)}
	}
	running := season("2026-01-01T00:00:00Z", "2026-07-01T00:00:00Z", "2026-12-31T00:00:00Z")

	tests := []struct {
		name         string
		in           CompetitionCounts
		wantState    SeasonState
		wantMembers  *int64
		wantComplete *float64
	}{
		{"a private competition: 3 forecasts of 2 props x 2 members",
			CompetitionCounts{IsPrivate: true, Members: 2, Forecasters: 2, Props: 2, Forecasts: 3},
			SeasonOpen, ptr(int64(2)), ptr(0.75)},
		{"a public competition: 1 forecast of 1 prop x 1 forecaster",
			CompetitionCounts{Dates: running, Forecasters: 1, Props: 1, Forecasts: 1},
			SeasonOpen, nil, ptr(1.0)},
		{"a public competition ignores any member count",
			CompetitionCounts{Dates: running, Members: 5, Forecasters: 2, Props: 4, Forecasts: 6},
			SeasonOpen, nil, ptr(0.75)},
		{"a private competition with no props has nothing to complete",
			CompetitionCounts{IsPrivate: true, Members: 3},
			SeasonOpen, ptr(int64(3)), nil},
		{"a private competition with no members has nothing to complete",
			CompetitionCounts{IsPrivate: true, Props: 3},
			SeasonOpen, ptr(int64(0)), nil},
		{"a public competition nobody has forecast in has nothing to complete",
			CompetitionCounts{Dates: running, Props: 3},
			SeasonOpen, nil, nil},
		{"a private competition uses members even when more people forecast",
			CompetitionCounts{IsPrivate: true, Members: 1, Forecasters: 2, Props: 2, Forecasts: 4},
			SeasonOpen, ptr(int64(1)), ptr(2.0)},
		{"an upcoming season",
			CompetitionCounts{Dates: season("2026-07-01T00:00:00Z", "2026-08-01T00:00:00Z", "2026-12-31T00:00:00Z")},
			SeasonUpcoming, nil, nil},
		{"a season being scored",
			CompetitionCounts{Dates: season("2026-01-01T00:00:00Z", "2026-02-01T00:00:00Z", "2026-12-31T00:00:00Z")},
			SeasonScoring, nil, nil},
		{"a finished season",
			CompetitionCounts{Dates: season("2025-01-01T00:00:00Z", "2025-02-01T00:00:00Z", "2025-12-31T00:00:00Z")},
			SeasonFinal, nil, nil},
	}
	rows := make([]CompetitionStats, 0, len(tests))
	for i, tt := range tests {
		tt.in.ID, tt.in.Name = int64(i+1), tt.name
		got := BuildCompetitionStats(tt.in, now)
		rows = append(rows, got)
		t.Run(tt.name, func(t *testing.T) {
			if got.ID != tt.in.ID || got.Name != tt.in.Name || got.Forecasters != tt.in.Forecasters ||
				got.Props != tt.in.Props || got.Forecasts != tt.in.Forecasts {
				t.Errorf("counts not carried over: %+v", got)
			}
			if got.State != tt.wantState {
				t.Errorf("state = %q, want %q", got.State, tt.wantState)
			}
			switch {
			case tt.wantMembers == nil && got.Members != nil:
				t.Errorf("members = %d, want null", *got.Members)
			case tt.wantMembers != nil && (got.Members == nil || *got.Members != *tt.wantMembers):
				t.Errorf("members = %v, want %d", got.Members, *tt.wantMembers)
			}
			switch {
			case tt.wantComplete == nil && got.Complete != nil:
				t.Errorf("complete = %v, want null", *got.Complete)
			case tt.wantComplete != nil && (got.Complete == nil || *got.Complete != *tt.wantComplete):
				t.Errorf("complete = %v, want %v", got.Complete, *tt.wantComplete)
			}
		})
	}

	t.Run("counts the open competitions, private ones included", func(t *testing.T) {
		if got := CountTakingForecasts(rows); got != 7 {
			t.Errorf("CountTakingForecasts = %d, want 7", got)
		}
		if got := CountTakingForecasts(nil); got != 0 {
			t.Errorf("CountTakingForecasts(nil) = %d, want 0", got)
		}
	})
}
