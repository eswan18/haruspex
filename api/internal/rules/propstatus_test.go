package rules

import (
	"testing"
	"time"
)

const statusNow = "2024-06-15T12:00:00Z"

// Ported from lib/prop-status.test.ts, describe("getPropStatus"), plus the
// "choice props" and "voided props" cases that call getPropStatus.
func TestGetPropStatus(t *testing.T) {
	now := at(t, statusNow)
	past := atp(t, "2024-06-10T12:00:00Z")
	future := atp(t, "2024-06-20T12:00:00Z")
	epoch := time.Unix(0, 0).UTC()

	tests := []struct {
		name string
		in   PropStatusInput
		want PropStatus
	}{
		{"should return resolved-yes when resolution is true",
			PropStatusInput{CloseDate: past, Resolution: ptr(true)}, PropStatusResolvedYes},
		{"should return resolved-no when resolution is false",
			PropStatusInput{CloseDate: past, Resolution: ptr(false)}, PropStatusResolvedNo},
		{"should prioritize resolution over dates",
			PropStatusInput{CloseDate: future, Resolution: ptr(true)}, PropStatusResolvedYes},
		{"should return open when no close date",
			PropStatusInput{}, PropStatusOpen},
		{"should return open when close date is in the future",
			PropStatusInput{CloseDate: future}, PropStatusOpen},
		{"should return open when close date is soon but still in the future",
			PropStatusInput{CloseDate: atp(t, "2024-06-16T10:00:00Z")}, PropStatusOpen},
		{"should return unresolved when past deadline and not resolved",
			PropStatusInput{CloseDate: atp(t, "2024-06-14T12:00:00Z")}, PropStatusUnresolved},
		{"should return unresolved when exactly at deadline",
			PropStatusInput{CloseDate: &now}, PropStatusUnresolved},
		{"choice props: returns resolved when isResolved is set and there is no boolean resolution (no date)",
			PropStatusInput{IsResolved: true}, PropStatusResolved},
		{"choice props: returns resolved when isResolved is set and there is no boolean resolution (epoch date)",
			PropStatusInput{CloseDate: &epoch, IsResolved: true}, PropStatusResolved},
		{"choice props: a boolean resolution still wins",
			PropStatusInput{Resolution: ptr(true), IsResolved: true}, PropStatusResolvedYes},
		{"voided props: reads voided even before the deadline",
			PropStatusInput{CloseDate: future, IsResolved: true, IsVoided: true}, PropStatusVoided},
		{"voided props: reads voided after the deadline, not resolved",
			PropStatusInput{CloseDate: past, IsResolved: true, IsVoided: true}, PropStatusVoided},
		// Not in the old suite: the inventory's remaining rows and the
		// millisecond rule.
		{"voided beats a boolean resolution",
			PropStatusInput{CloseDate: past, Resolution: ptr(true), IsVoided: true}, PropStatusVoided},
		{"one millisecond before the deadline is open",
			PropStatusInput{CloseDate: atp(t, "2024-06-15T12:00:00.001Z")}, PropStatusOpen},
		{"a deadline later within the same millisecond is already past (JavaScript Date precision)",
			PropStatusInput{CloseDate: atp(t, "2024-06-15T12:00:00.000900Z")}, PropStatusUnresolved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.in.Now = now
			if got := GetPropStatus(tt.in); got != tt.want {
				t.Errorf("GetPropStatus = %q, want %q", got, tt.want)
			}
		})
	}
}

// Ported from describe("getPropStatusFromProp") and the FromProp cases under
// "choice props" and "voided props".
func TestGetPropStatusFromProp(t *testing.T) {
	now := at(t, statusNow)
	past := atp(t, "2024-06-10T12:00:00Z")
	future := atp(t, "2024-06-20T12:00:00Z")

	tests := []struct {
		name string
		prop PropDeadlines
		want PropStatus
	}{
		{"should use prop_forecasts_due_date for private competitions",
			PropDeadlines{PropForecastsDueDate: future, CompetitionForecastsCloseDate: past, CompetitionIsPrivate: ptr(true)},
			PropStatusOpen},
		{"should use competition_forecasts_close_date for public competitions",
			PropDeadlines{PropForecastsDueDate: future, CompetitionForecastsCloseDate: past, CompetitionIsPrivate: ptr(false)},
			PropStatusUnresolved},
		{"should use the prop's own date when it belongs to no competition",
			PropDeadlines{PropForecastsDueDate: past},
			PropStatusUnresolved},
		{"should handle missing dates gracefully",
			PropDeadlines{},
			PropStatusOpen},
		{"should return resolution status regardless of competition type",
			PropDeadlines{PropForecastsDueDate: future, CompetitionIsPrivate: ptr(true), Resolution: ptr(true)},
			PropStatusResolvedYes},
		{"choice props: getPropStatusFromProp reads resolution_id (set)",
			PropDeadlines{ResolutionID: ptr(int64(7))},
			PropStatusResolved},
		{"choice props: getPropStatusFromProp reads resolution_id (null)",
			PropDeadlines{},
			PropStatusOpen},
		{"voided props: getPropStatusFromProp reads resolution_voided (true)",
			PropDeadlines{PropForecastsDueDate: past, ResolutionID: ptr(int64(7)), ResolutionVoided: ptr(true)},
			PropStatusVoided},
		{"voided props: getPropStatusFromProp reads resolution_voided (false)",
			PropDeadlines{PropForecastsDueDate: past, ResolutionID: ptr(int64(7)), ResolutionVoided: ptr(false)},
			PropStatusResolved},
		// The inventory's table rows (operations.md 3.1) not covered above.
		{"private competition, prop due past, competition close future: prop date used",
			PropDeadlines{PropForecastsDueDate: past, CompetitionForecastsCloseDate: future, CompetitionIsPrivate: ptr(true)},
			PropStatusUnresolved},
		{"public competition, competition close future, prop due past: competition date used",
			PropDeadlines{PropForecastsDueDate: past, CompetitionForecastsCloseDate: future, CompetitionIsPrivate: ptr(false)},
			PropStatusOpen},
		{"private competition with no prop date is open whatever the competition date",
			PropDeadlines{CompetitionForecastsCloseDate: past, CompetitionIsPrivate: ptr(true)},
			PropStatusOpen},
		{"public competition falls back to the prop's own date",
			PropDeadlines{PropForecastsDueDate: past, CompetitionIsPrivate: ptr(false)},
			PropStatusUnresolved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GetPropStatusFromProp(tt.prop, now); got != tt.want {
				t.Errorf("GetPropStatusFromProp = %q, want %q", got, tt.want)
			}
		})
	}
}

// Ported from describe("getPropStatusLabel") and the two label cases under
// "choice props" and "voided props".
func TestPropStatusLabel(t *testing.T) {
	tests := []struct {
		status PropStatus
		want   string
	}{
		{PropStatusOpen, "Open"},
		{PropStatusUnresolved, "Unresolved"},
		{PropStatusResolvedYes, "Yes"},
		{PropStatusResolvedNo, "No"},
		{PropStatusResolved, "Resolved"},
		{PropStatusVoided, "Voided"},
		{PropStatus("nonsense"), ""},
	}
	for _, tt := range tests {
		t.Run("should return correct label for "+string(tt.status), func(t *testing.T) {
			if got := tt.status.Label(); got != tt.want {
				t.Errorf("Label = %q, want %q", got, tt.want)
			}
		})
	}
}

// Ported from describe("isOpenInCompetition"). The old fixture defaults to no
// prop date, a future competition close date and no resolution.
func TestIsOpenInCompetition(t *testing.T) {
	now := at(t, statusNow)
	past := atp(t, "2024-06-10T12:00:00Z")
	future := atp(t, "2024-06-20T12:00:00Z")
	seven := ptr(int64(7))

	tests := []struct {
		name      string
		prop      PropDeadlines
		isPrivate bool
		want      bool
	}{
		{"is open before the season's deadline in a public competition",
			PropDeadlines{CompetitionForecastsCloseDate: future}, false, true},
		{"is open before the season's deadline in a public competition (past)",
			PropDeadlines{CompetitionForecastsCloseDate: past}, false, false},
		{"reads the prop's own deadline in a private competition (past)",
			PropDeadlines{PropForecastsDueDate: past, CompetitionForecastsCloseDate: future}, true, false},
		{"reads the prop's own deadline in a private competition (none)",
			PropDeadlines{CompetitionForecastsCloseDate: future}, true, true},
		{"is closed once resolved, even before the deadline (public)",
			PropDeadlines{CompetitionForecastsCloseDate: future, ResolutionID: seven}, false, false},
		{"is closed once resolved, even before the deadline (private)",
			PropDeadlines{PropForecastsDueDate: future, CompetitionForecastsCloseDate: future, ResolutionID: seven}, true, false},
		{"is closed once voided, even before the deadline",
			PropDeadlines{CompetitionForecastsCloseDate: future, ResolutionID: seven, ResolutionVoided: ptr(true)}, false, false},
		// Not in the old suite: the strict boundary.
		{"is closed exactly at the deadline",
			PropDeadlines{CompetitionForecastsCloseDate: &now}, false, false},
		{"a public prop with no effective date is open",
			PropDeadlines{PropForecastsDueDate: past}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsOpenInCompetition(tt.prop, tt.isPrivate, now); got != tt.want {
				t.Errorf("IsOpenInCompetition = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestForecastingClosed(t *testing.T) {
	now := at(t, statusNow)
	tests := []struct {
		name  string
		close *time.Time
		want  bool
	}{
		{"no deadline never closes", nil, false},
		{"a future deadline is open", atp(t, "2024-06-15T12:00:00.001Z"), false},
		{"exactly at the deadline is refused", &now, true},
		{"past the deadline is refused", atp(t, "2024-06-14T12:00:00Z"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ForecastingClosed(tt.close, now); got != tt.want {
				t.Errorf("ForecastingClosed = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTextHelpers(t *testing.T) {
	if got := TrimText(string(rune(0xFEFF)) + "\t A " + string(rune(0x2003)) + "\n"); got != "A" {
		t.Errorf("TrimText = %q, want %q", got, "A")
	}
	// U+0085 is whitespace to Go's TrimSpace but not to JavaScript's trim.
	if got := TrimText("\u0085A\u0085"); got != "\u0085A\u0085" {
		t.Errorf("TrimText trimmed U+0085: %q", got)
	}
	if got := TextLength("a\U0001F600é"); got != 4 {
		t.Errorf("TextLength = %d, want 4 (an emoji is two UTF-16 units)", got)
	}
}
