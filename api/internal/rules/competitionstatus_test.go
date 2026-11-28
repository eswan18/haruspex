package rules

import "testing"

func seasonDates(t *testing.T) SeasonDates {
	t.Helper()
	return SeasonDates{
		ForecastsOpenDate:  atp(t, "2026-01-01T00:00:00Z"),
		ForecastsCloseDate: atp(t, "2026-02-01T00:00:00Z"),
		EndDate:            atp(t, "2026-12-31T00:00:00Z"),
	}
}

// Ported from lib/competition-status.test.ts, describe("schedulesByProp").
func TestSchedulesByProp(t *testing.T) {
	missingEnd := seasonDates(t)
	missingEnd.EndDate = nil
	tests := []struct {
		name  string
		dates SeasonDates
		want  bool
	}{
		{"is true when the competition has no season dates", SeasonDates{}, true},
		{"is false when the competition has season dates", seasonDates(t), false},
		{"is true when any one season date is missing", missingEnd, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SchedulesByProp(tt.dates); got != tt.want {
				t.Errorf("SchedulesByProp = %v, want %v", got, tt.want)
			}
		})
	}
}

// Ported from describe("newPropAudience").
func TestNewPropAudienceFor(t *testing.T) {
	tests := []struct {
		name      string
		dates     SeasonDates
		isPrivate bool
		want      NewPropAudience
	}{
		{"announces a private competition's new props to its members", SeasonDates{}, true, AudienceMembers},
		{"announces nothing for a public competition with season dates", seasonDates(t), false, AudienceNone},
		{"announces nothing for a public competition that schedules by prop", SeasonDates{}, false, AudienceNone},
		{"announces nothing for a competition with a shared timeline", seasonDates(t), true, AudienceNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewPropAudienceFor(tt.dates, tt.isPrivate); got != tt.want {
				t.Errorf("NewPropAudienceFor = %q, want %q", got, tt.want)
			}
		})
	}
}

// getCompetitionStatus had no unit test of its own; these are the rules of
// operations.md section 3.6, boundaries included.
func TestGetCompetitionStatus(t *testing.T) {
	missingOpen, missingClose, missingEnd := seasonDates(t), seasonDates(t), seasonDates(t)
	missingOpen.ForecastsOpenDate = nil
	missingClose.ForecastsCloseDate = nil
	missingEnd.EndDate = nil

	tests := []struct {
		name  string
		dates SeasonDates
		now   string
		want  CompetitionStatus
	}{
		{"no dates is private", SeasonDates{}, "2026-06-01T00:00:00Z", CompetitionPrivate},
		{"a missing opening date is private", missingOpen, "2026-06-01T00:00:00Z", CompetitionPrivate},
		{"a missing close date is private", missingClose, "2026-06-01T00:00:00Z", CompetitionPrivate},
		{"a missing end date is private", missingEnd, "2026-06-01T00:00:00Z", CompetitionPrivate},
		{"before it opens is upcoming", seasonDates(t), "2025-12-31T23:59:59.999Z", CompetitionUpcoming},
		{"exactly at the opening is already forecasts-open", seasonDates(t), "2026-01-01T00:00:00Z", CompetitionForecastsOpen},
		{"between open and close is forecasts-open", seasonDates(t), "2026-01-15T00:00:00Z", CompetitionForecastsOpen},
		{"a millisecond before the close is forecasts-open", seasonDates(t), "2026-01-31T23:59:59.999Z", CompetitionForecastsOpen},
		{"exactly at the close is forecasts-closed", seasonDates(t), "2026-02-01T00:00:00Z", CompetitionForecastsClosed},
		{"between close and end is forecasts-closed", seasonDates(t), "2026-06-01T00:00:00Z", CompetitionForecastsClosed},
		{"exactly at the end is ended", seasonDates(t), "2026-12-31T00:00:00Z", CompetitionEnded},
		{"after the end is ended", seasonDates(t), "2027-01-01T00:00:00Z", CompetitionEnded},
		{"within the opening millisecond counts as open (JavaScript Date precision)", SeasonDates{
			ForecastsOpenDate:  atp(t, "2026-01-01T00:00:00.000900Z"),
			ForecastsCloseDate: atp(t, "2026-02-01T00:00:00Z"),
			EndDate:            atp(t, "2026-12-31T00:00:00Z"),
		}, "2026-01-01T00:00:00.000100Z", CompetitionForecastsOpen},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GetCompetitionStatus(tt.dates, at(t, tt.now)); got != tt.want {
				t.Errorf("GetCompetitionStatus = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSeasonStateOf(t *testing.T) {
	tests := []struct {
		status CompetitionStatus
		want   SeasonState
		label  string
	}{
		{CompetitionUpcoming, SeasonUpcoming, "Upcoming"},
		{CompetitionForecastsOpen, SeasonOpen, "Open"},
		{CompetitionPrivate, SeasonOpen, "Open"},
		{CompetitionForecastsClosed, SeasonScoring, "Scoring"},
		{CompetitionEnded, SeasonFinal, "Final"},
		{CompetitionStatus("nonsense"), "", ""},
	}
	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			got := SeasonStateOf(tt.status)
			if got != tt.want {
				t.Errorf("SeasonStateOf = %q, want %q", got, tt.want)
			}
			if got.Label() != tt.label {
				t.Errorf("Label = %q, want %q", got.Label(), tt.label)
			}
		})
	}
}
