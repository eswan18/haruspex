package rules

import "time"

// Almost all of lib/admin-stats.ts is SQL, which belongs to the store. What
// is here is the arithmetic it did on the rows afterwards, and the constants
// the queries share.

// ChartPeriods is how many months and weeks the sign-up and forecaster charts
// cover.
const ChartPeriods = 12

// How many periods each active-users series covers, ending with the current
// one.
const (
	ActiveDayPeriods   = 30
	ActiveWeekPeriods  = 26
	ActiveMonthPeriods = 12
)

// CompetitionCounts is one competition's row from the admin statistics query.
type CompetitionCounts struct {
	ID        int64
	Name      string
	IsPrivate bool
	Dates     SeasonDates
	// Members is the count of competition_members rows.
	Members int64
	// Forecasters is the count of distinct users with a forecast on any of
	// its props.
	Forecasters int64
	Props       int64
	Forecasts   int64
}

// CompetitionStats is one competition on the admin Stats page. The JSON names
// are the old ones.
type CompetitionStats struct {
	ID    int64       `json:"id"`
	Name  string      `json:"name"`
	State SeasonState `json:"state"`
	// Members is nil for a public competition, which has none.
	Members     *int64 `json:"members"`
	Forecasters int64  `json:"forecasters"`
	Props       int64  `json:"props"`
	Forecasts   int64  `json:"forecasts"`
	// Complete is forecasts made out of those that could be, or nil when
	// none could be yet.
	Complete *float64 `json:"complete"`
}

// BuildCompetitionStats turns a competition's counts into its Stats row at
// now. The state is the season state of its status, so every private
// competition reads "open". Completeness is forecasts / (props x members) for
// a private competition and forecasts / (props x forecasters) for a public
// one, where anyone may join and the people who did are the denominator; it
// is nil when that denominator is zero. It can exceed 1 (a site admin may
// forecast in a private competition without being a member); the old code
// did not cap it and neither does this.
func BuildCompetitionStats(c CompetitionCounts, now time.Time) CompetitionStats {
	stats := CompetitionStats{
		ID:          c.ID,
		Name:        c.Name,
		State:       SeasonStateOf(GetCompetitionStatus(c.Dates, now)),
		Forecasters: c.Forecasters,
		Props:       c.Props,
		Forecasts:   c.Forecasts,
	}
	people := c.Forecasters
	if c.IsPrivate {
		members := c.Members
		stats.Members = &members
		people = members
	}
	if possible := c.Props * people; possible > 0 {
		complete := float64(c.Forecasts) / float64(possible)
		stats.Complete = &complete
	}
	return stats
}

// CountTakingForecasts is how many competitions are in the "open" state,
// which includes every private one.
func CountTakingForecasts(rows []CompetitionStats) int {
	n := 0
	for _, row := range rows {
		if row.State == SeasonOpen {
			n++
		}
	}
	return n
}
