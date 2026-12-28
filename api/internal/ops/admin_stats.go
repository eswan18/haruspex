package ops

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

// GetAdminStats returns everything the admin Stats page shows, as of the
// service's clock (E35, A/getAdminStats over lib/admin-stats.ts
// loadAdminStats). Signed in, then site admin, with two messages.
//
// One transaction as the caller: the queries read through row-level
// security as a site admin, whose policies see every row, as the old code
// did. The SQL is the old SQL, less test accounts (store.LoadAdminStats); what was arithmetic on
// the rows afterwards is rules' (BuildCompetitionStats,
// CountTakingForecasts), and the notification list follows notify's
// registry, in its order, with its labels.
func (s *Service) GetAdminStats(ctx context.Context, caller *Caller) (*AdminStats, error) {
	const operation = "getAdminStats"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in to see stats")
	}
	if !caller.IsAdmin() {
		return nil, Unauthorized("Only admins can see stats")
	}
	// The figures cover every private competition, which a token never
	// sees (the member view). There is no member's version of this page,
	// so a token gets none of it.
	if caller.Bearer {
		return nil, Unauthorized("Stats are not available to API tokens")
	}
	// Whole milliseconds, as the old code's Date: as_of and every boundary
	// the queries compute from it are what they were.
	now := s.now().UTC().Truncate(time.Millisecond)
	optional := notify.OptionalTypes()
	optOut := make([]store.OptOutType, len(optional))
	for i, t := range optional {
		optOut[i] = store.OptOutType{Type: string(t), Default: notify.DefaultFor(t)}
	}
	var rows store.AdminStatsRows
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		rows, err = store.LoadAdminStats(ctx, tx, now, optOut, rules.ChartPeriods, store.ActiveSeriesLengths{
			Days: rules.ActiveDayPeriods, Weeks: rules.ActiveWeekPeriods, Months: rules.ActiveMonthPeriods,
		})
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to load stats", err)
	}

	competitions := make([]rules.CompetitionStats, len(rows.Competitions))
	for i, c := range rows.Competitions {
		competitions[i] = rules.BuildCompetitionStats(rules.CompetitionCounts{
			ID: c.ID, Name: c.Name, IsPrivate: c.IsPrivate,
			Dates:   rules.SeasonDates{ForecastsOpenDate: c.ForecastsOpenDate, ForecastsCloseDate: c.ForecastsCloseDate, EndDate: c.EndDate},
			Members: c.Members, Forecasters: c.Forecasters, Props: c.Props, Forecasts: c.Forecasts,
		}, now)
	}
	out := &AdminStats{
		AsOf: now,
		Users: UserCounts{
			Active: rows.Users.Active, Deactivated: rows.Users.Deactivated,
			NewThisMonth: rows.Users.NewThisMonth, NewLastMonth: rows.Users.NewLastMonth,
		},
		Forecasts: ForecastCounts{Total: rows.Forecasts.Total, Last7Days: rows.Forecasts.Last7Days},
		Props:     PropCounts{InCompetitions: rows.Props.InCompetitions, Personal: rows.Props.Personal},
		Competitions: CompetitionsStats{
			Total:           int64(len(competitions)),
			TakingForecasts: int64(rules.CountTakingForecasts(competitions)),
			Rows:            make([]CompetitionStats, len(competitions)),
		},
		Suggestions: SuggestionCounts{
			Pending: rows.Suggestions.Pending, Accepted: rows.Suggestions.Accepted, Rejected: rows.Suggestions.Rejected,
		},
		Notifications: make([]NotificationOptOut, len(optional)),
		ActiveUsers: ActiveUserStats{
			Today: rows.Active.Today, Last7Days: rows.Active.Last7Days,
			Last30Days: rows.Active.Last30Days, Last30DaysStillActive: rows.Active.Last30DaysStillActive,
			Daily: periodCounts(rows.ActiveDaily), Weekly: periodCounts(rows.ActiveWeekly), Monthly: periodCounts(rows.ActiveMonthly),
		},
		SignupsByMonth:    periodCounts(rows.SignupsByMonth),
		ForecastersByWeek: periodCounts(rows.ForecastersByWeek),
	}
	for i, c := range competitions {
		out.Competitions.Rows[i] = competitionStatsFrom(c)
	}
	for i, t := range optional {
		spec, ok := notify.Lookup(string(t))
		if !ok {
			return nil, s.failure(ctx, operation, "Failed to load stats", fmt.Errorf("notification type %q is not in the registry", t))
		}
		out.Notifications[i] = NotificationOptOut{
			Type: OptionalNotificationType(t), Label: spec.Label, Description: spec.Description, Off: rows.OptedOut[i],
		}
	}
	return out, nil
}
