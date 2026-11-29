package rules

import "time"

// CompetitionStatus is where a competition sits relative to now. Ported from
// lib/competition-status.ts.
type CompetitionStatus string

const (
	CompetitionUpcoming        CompetitionStatus = "upcoming"
	CompetitionForecastsOpen   CompetitionStatus = "forecasts-open"
	CompetitionForecastsClosed CompetitionStatus = "forecasts-closed"
	CompetitionEnded           CompetitionStatus = "ended"
	// CompetitionPrivate: no season dates; deadlines live on each prop.
	CompetitionPrivate CompetitionStatus = "private"
)

// SeasonDates are a competition's three season dates. A private competition
// has none of them; a public one has all three (CHECK constraints).
type SeasonDates struct {
	ForecastsOpenDate  *time.Time
	ForecastsCloseDate *time.Time
	EndDate            *time.Time
}

// GetCompetitionStatus places a competition on its timeline at now. Any
// missing date means "private", whatever is_private says. Otherwise every
// comparison is a strict "now < date": at exactly the opening instant the
// competition is already forecasts-open, at exactly the close it is
// forecasts-closed, at exactly the end it is ended. Instants are compared at
// millisecond precision, as JavaScript Dates were (see millis).
func GetCompetitionStatus(dates SeasonDates, now time.Time) CompetitionStatus {
	if SchedulesByProp(dates) {
		return CompetitionPrivate
	}
	n := millis(now)
	switch {
	case n < millis(*dates.ForecastsOpenDate):
		return CompetitionUpcoming
	case n < millis(*dates.ForecastsCloseDate):
		return CompetitionForecastsOpen
	case n < millis(*dates.EndDate):
		return CompetitionForecastsClosed
	}
	return CompetitionEnded
}

// SchedulesByProp reports whether a competition's deadlines live on each prop
// and not on the season: any one of the three dates is missing. Today that is
// exactly the private competitions, but it is asked of the dates so it stays
// right if that pairing changes.
func SchedulesByProp(dates SeasonDates) bool {
	return dates.ForecastsOpenDate == nil || dates.ForecastsCloseDate == nil || dates.EndDate == nil
}

// NewPropAudience is who hears about a new prop.
type NewPropAudience string

const (
	// AudienceNone: nobody is emailed. It is the zero value, standing in for
	// the old null.
	AudienceNone NewPropAudience = ""
	// AudienceMembers: the competition's members.
	AudienceMembers NewPropAudience = "members"
)

// NewPropAudienceFor says who should be emailed when a prop is added to a
// competition. Only a competition that schedules by prop announces its props,
// and of those only a private one has anyone to tell: a public competition
// has no members, so it announces nothing even if it were to schedule by
// prop.
func NewPropAudienceFor(dates SeasonDates, isPrivate bool) NewPropAudience {
	if !SchedulesByProp(dates) || !isPrivate {
		return AudienceNone
	}
	return AudienceMembers
}

// SeasonState is a competition's lifecycle state as the stamp and the admin
// statistics show it. It has four values where CompetitionStatus has five,
// because privacy is not a stage of life: a private competition is taking
// forecasts, so it reads "open".
type SeasonState string

const (
	SeasonUpcoming SeasonState = "upcoming"
	SeasonOpen     SeasonState = "open"
	SeasonScoring  SeasonState = "scoring"
	SeasonFinal    SeasonState = "final"
)

// SeasonStateOf maps a status to its lifecycle state: upcoming to upcoming;
// forecasts-open and private to open; forecasts-closed to scoring; ended to
// final. An unknown status has none. (From
// components/competition-stamp/competition-stamp.tsx, which lib/admin-stats.ts
// used.)
func SeasonStateOf(status CompetitionStatus) SeasonState {
	switch status {
	case CompetitionUpcoming:
		return SeasonUpcoming
	case CompetitionForecastsOpen, CompetitionPrivate:
		return SeasonOpen
	case CompetitionForecastsClosed:
		return SeasonScoring
	case CompetitionEnded:
		return SeasonFinal
	}
	return ""
}

// Label is the season state as readers see it.
func (s SeasonState) Label() string {
	switch s {
	case SeasonUpcoming:
		return "Upcoming"
	case SeasonOpen:
		return "Open"
	case SeasonScoring:
		return "Scoring"
	case SeasonFinal:
		return "Final"
	}
	return ""
}
