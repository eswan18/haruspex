package rules

import "time"

// PropStatus is where a prop is in its life. Ported from lib/prop-status.ts.
type PropStatus string

const (
	// PropStatusOpen: forecasts are still accepted.
	PropStatusOpen PropStatus = "open"
	// PropStatusUnresolved: past its deadline, awaiting resolution.
	PropStatusUnresolved PropStatus = "unresolved"
	// PropStatusResolvedYes: a yes/no prop resolved true.
	PropStatusResolvedYes PropStatus = "resolved-yes"
	// PropStatusResolvedNo: a yes/no prop resolved false.
	PropStatusResolvedNo PropStatus = "resolved-no"
	// PropStatusResolved: settled without a yes/no answer (choice props).
	PropStatusResolved PropStatus = "resolved"
	// PropStatusVoided: settled with no outcome; scored for nobody.
	PropStatusVoided PropStatus = "voided"
)

// PropStatusInput is what GetPropStatus needs beyond the two values it always
// took. Now is required: the old default of "the current time" would make
// this package read a clock.
type PropStatusInput struct {
	// CloseDate is the forecast deadline that applies; nil means none.
	CloseDate *time.Time
	// Resolution is the yes/no answer; nil for an unresolved prop, a choice
	// prop and a void.
	Resolution *bool
	// IsResolved says a resolution row exists. Choice props settle with a nil
	// Resolution, so this is what makes them read "resolved".
	IsResolved bool
	// IsVoided says the prop was voided. It beats everything else.
	IsVoided bool
	// Now is the instant to judge the deadline against.
	Now time.Time
}

// GetPropStatus decides a prop's status. The first rule that matches wins:
// voided; a yes/no answer; settled without one; no deadline (open); deadline
// reached (unresolved); otherwise open.
//
// A prop exactly at its deadline is unresolved, not open: the comparison is
// "time left <= 0". Instants are compared at millisecond precision, as
// JavaScript Dates were (see millis).
func GetPropStatus(in PropStatusInput) PropStatus {
	if in.IsVoided {
		return PropStatusVoided
	}
	if in.Resolution != nil {
		if *in.Resolution {
			return PropStatusResolvedYes
		}
		return PropStatusResolvedNo
	}
	if in.IsResolved {
		return PropStatusResolved
	}
	if in.CloseDate == nil {
		return PropStatusOpen
	}
	if millis(*in.CloseDate)-millis(in.Now) <= 0 {
		return PropStatusUnresolved
	}
	return PropStatusOpen
}

// PropDeadlines carries the columns of v_props (or v_forecasts) that decide a
// prop's status. The field names follow the view's columns.
type PropDeadlines struct {
	// PropForecastsDueDate is the prop's own deadline (props.forecasts_due_date).
	PropForecastsDueDate *time.Time
	// CompetitionForecastsCloseDate is the view column of that name, which is
	// already COALESCE(prop's own date, competition's close date): the
	// effective deadline, despite the name.
	CompetitionForecastsCloseDate *time.Time
	// CompetitionIsPrivate is nil for a personal prop, which has no competition.
	CompetitionIsPrivate *bool
	// Resolution is the yes/no answer, nil otherwise.
	Resolution *bool
	// ResolutionID is non-nil once the prop is settled in any way.
	ResolutionID *int64
	// ResolutionVoided is nil while unresolved, false when answered, true
	// when voided.
	ResolutionVoided *bool
}

// GetPropStatusFromProp picks the deadline that applies to the prop and
// returns its status at now.
//
// A private competition's prop uses its own date. Anything else (a public
// competition, or no competition at all: CompetitionIsPrivate false or nil)
// uses the view's effective close date and falls back to the prop's own.
// Without that fallback a personal prop would read "open" for ever.
func GetPropStatusFromProp(prop PropDeadlines, now time.Time) PropStatus {
	var closeDate *time.Time
	if prop.CompetitionIsPrivate != nil && *prop.CompetitionIsPrivate {
		closeDate = prop.PropForecastsDueDate
	} else if prop.CompetitionForecastsCloseDate != nil {
		closeDate = prop.CompetitionForecastsCloseDate
	} else {
		closeDate = prop.PropForecastsDueDate
	}
	return GetPropStatus(PropStatusInput{
		CloseDate:  closeDate,
		Resolution: prop.Resolution,
		IsResolved: prop.ResolutionID != nil,
		IsVoided:   prop.ResolutionVoided != nil && *prop.ResolutionVoided,
		Now:        now,
	})
}

// IsOpenInCompetition reports whether a competition's prop still takes
// forecasts: it has not been settled (an answer or a void, even before the
// deadline) and its deadline is absent or strictly in the future. The
// deadline is the prop's own in a private competition and the view's
// effective close date in a public one.
//
// Unlike GetPropStatusFromProp there is no fallback between the two dates;
// the old function had none.
func IsOpenInCompetition(prop PropDeadlines, isPrivate bool, now time.Time) bool {
	if prop.ResolutionID != nil {
		return false
	}
	due := prop.CompetitionForecastsCloseDate
	if isPrivate {
		due = prop.PropForecastsDueDate
	}
	return due == nil || millis(*due) > millis(now)
}

// ForecastingClosed reports whether a forecast written at now must be refused
// for the effective close date (v_props.competition_forecasts_close_date).
// The old write paths tested "closeDate && closeDate <= new Date()": no
// deadline never closes, and a forecast at exactly the deadline is refused.
// Nothing else gates forecasting: not the opening date, not a resolution.
func ForecastingClosed(closeDate *time.Time, now time.Time) bool {
	return closeDate != nil && millis(*closeDate) <= millis(now)
}

// Label is the word shown to readers for the status. An unknown status has
// no label (the old switch returned undefined for one).
func (s PropStatus) Label() string {
	switch s {
	case PropStatusOpen:
		return "Open"
	case PropStatusUnresolved:
		return "Unresolved"
	case PropStatusResolvedYes:
		return "Yes"
	case PropStatusResolvedNo:
		return "No"
	case PropStatusResolved:
		return "Resolved"
	case PropStatusVoided:
		return "Voided"
	}
	return ""
}
