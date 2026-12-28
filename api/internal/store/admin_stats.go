package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/db"
)

// The admin Stats page's queries (the old lib/admin-stats.ts loadAdminStats),
// word for word apart from the placeholders and the change below. They run as a site admin under
// row-level security (the operation's transaction), whose policies see every
// row; users has no row-level security at all.
//
// Every month, week and day boundary is UTC: each date_trunc works on a
// timestamp (no zone) already in UTC, because date_trunc on a timestamptz or
// a bare date would go through the session's time zone. Weeks start Monday
// (date_trunc('week')). now is passed in, never SQL's now(), so the figures
// are as of the application's clock.
//
// CHANGED since: test accounts (users.is_test), and their forecasts, active
// days, memberships and personal props, are left out of every figure. The
// competition props and suggestions they wrote are not: a prop is everyone's
// to forecast, and suggestions are a queue to be worked through.

// notByTest is the condition that the user id in column is not a test
// account's. users has no row-level security, so the list is always whole.
// column is fixed text from this file.
func notByTest(column string) string {
	return column + ` NOT IN (SELECT id FROM users WHERE is_test)`
}

// UserFigures are the users table's counts.
type UserFigures struct {
	Active, Deactivated, NewThisMonth, NewLastMonth int64
}

// ForecastFigures are the forecasts table's counts. Last7Days counts rows
// created at or after now minus seven days.
type ForecastFigures struct {
	Total, Last7Days int64
}

// PropFigures split props by whether they belong to a competition. Personal
// counts every prop with no competition, ownerless standalone props
// included.
type PropFigures struct {
	InCompetitions, Personal int64
}

// CompetitionFigures is one competition's row, newest first.
type CompetitionFigures struct {
	ID                 int64
	Name               string
	IsPrivate          bool
	ForecastsOpenDate  *time.Time
	ForecastsCloseDate *time.Time
	EndDate            *time.Time
	Members            int64
	Props              int64
	Forecasts          int64
	Forecasters        int64
}

// SuggestionFigures count suggestions by status.
type SuggestionFigures struct {
	Pending, Accepted, Rejected int64
}

// OptOutType is one optional notification type and its registry default,
// for counting who does not get it. The store does not know the registry.
type OptOutType struct {
	Type    string
	Default bool
}

// ActiveFigures are the distinct active users today, in the last 7 days and
// in the last 30, and of the last 30 those whose account is still active.
type ActiveFigures struct {
	Today, Last7Days, Last30Days, Last30DaysStillActive int64
}

// PeriodCount is one bucket of a series: the first instant of the UTC period
// and its count.
type PeriodCount struct {
	Start time.Time
	Count int64
}

// AdminStatsRows is everything the Stats page shows, before the arithmetic.
type AdminStatsRows struct {
	Users        UserFigures
	Forecasts    ForecastFigures
	Props        PropFigures
	Competitions []CompetitionFigures
	Suggestions  SuggestionFigures
	// OptedOut is, per type in the order given, the active users for whom
	// the type is not enabled (an explicit off, or a default of off).
	OptedOut          []int64
	Active            ActiveFigures
	ActiveDaily       []PeriodCount
	ActiveWeekly      []PeriodCount
	ActiveMonthly     []PeriodCount
	SignupsByMonth    []PeriodCount
	ForecastersByWeek []PeriodCount
}

// ActiveSeriesLengths says how many periods each active-users series covers,
// ending with the current one; ChartPeriods how many months and weeks the
// two charts cover. They are rules' constants, passed in.
type ActiveSeriesLengths struct {
	Days, Weeks, Months int
}

// LoadAdminStats runs the Stats page's twelve queries, one after another on
// q (the old code issued them together on one transaction, which its driver
// also ran one at a time).
func LoadAdminStats(ctx context.Context, q db.Querier, now time.Time, optOut []OptOutType, chartPeriods int, active ActiveSeriesLengths) (AdminStatsRows, error) {
	var out AdminStatsRows
	var err error
	if out.Users, err = userFigures(ctx, q, now); err != nil {
		return out, err
	}
	if out.Forecasts, err = forecastFigures(ctx, q, now); err != nil {
		return out, err
	}
	if out.Props, err = propFigures(ctx, q); err != nil {
		return out, err
	}
	if out.Competitions, err = competitionFigures(ctx, q); err != nil {
		return out, err
	}
	if out.Suggestions, err = suggestionFigures(ctx, q); err != nil {
		return out, err
	}
	if out.OptedOut, err = optedOut(ctx, q, optOut); err != nil {
		return out, err
	}
	if out.SignupsByMonth, err = signupsByMonth(ctx, q, now, chartPeriods); err != nil {
		return out, err
	}
	if out.ForecastersByWeek, err = forecastersByWeek(ctx, q, now, chartPeriods); err != nil {
		return out, err
	}
	if out.Active, err = activeFigures(ctx, q, now); err != nil {
		return out, err
	}
	if out.ActiveDaily, err = activeSeries(ctx, q, now, "day", active.Days); err != nil {
		return out, err
	}
	if out.ActiveWeekly, err = activeSeries(ctx, q, now, "week", active.Weeks); err != nil {
		return out, err
	}
	if out.ActiveMonthly, err = activeSeries(ctx, q, now, "month", active.Months); err != nil {
		return out, err
	}
	return out, nil
}

func userFigures(ctx context.Context, q db.Querier, now time.Time) (UserFigures, error) {
	var f UserFigures
	err := q.QueryRow(ctx, `
SELECT
  count(*) FILTER (WHERE deactivated_at IS NULL),
  count(*) FILTER (WHERE deactivated_at IS NOT NULL),
  count(*) FILTER (WHERE created_at >= date_trunc('month', $1::timestamptz AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'),
  count(*) FILTER (WHERE created_at >= (date_trunc('month', $1::timestamptz AT TIME ZONE 'UTC') - interval '1 month') AT TIME ZONE 'UTC'
                     AND created_at < date_trunc('month', $1::timestamptz AT TIME ZONE 'UTC') AT TIME ZONE 'UTC')
FROM users
WHERE NOT is_test`, now).Scan(&f.Active, &f.Deactivated, &f.NewThisMonth, &f.NewLastMonth)
	if err != nil {
		return f, fmt.Errorf("counting users: %w", err)
	}
	return f, nil
}

func forecastFigures(ctx context.Context, q db.Querier, now time.Time) (ForecastFigures, error) {
	var f ForecastFigures
	err := q.QueryRow(ctx, `
SELECT count(*), count(*) FILTER (WHERE created_at >= $1::timestamptz - interval '7 days')
FROM forecasts
WHERE `+notByTest("user_id"), now).Scan(&f.Total, &f.Last7Days)
	if err != nil {
		return f, fmt.Errorf("counting forecasts: %w", err)
	}
	return f, nil
}

func propFigures(ctx context.Context, q db.Querier) (PropFigures, error) {
	var f PropFigures
	err := q.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE competition_id IS NOT NULL),
  count(*) FILTER (WHERE competition_id IS NULL AND (user_id IS NULL OR `+notByTest("user_id")+`))
FROM props`).Scan(&f.InCompetitions, &f.Personal)
	if err != nil {
		return f, fmt.Errorf("counting props: %w", err)
	}
	return f, nil
}

func competitionFigures(ctx context.Context, q db.Querier) ([]CompetitionFigures, error) {
	rows, err := q.Query(ctx, `
SELECT c.id, c.name, c.is_private, c.forecasts_open_date, c.forecasts_close_date, c.end_date,
  (SELECT count(*) FROM competition_members m WHERE m.competition_id = c.id AND `+notByTest("m.user_id")+`) AS members,
  (SELECT count(*) FROM props p WHERE p.competition_id = c.id) AS props,
  (SELECT count(*) FROM forecasts f JOIN props p ON p.id = f.prop_id WHERE p.competition_id = c.id AND `+notByTest("f.user_id")+`) AS forecasts,
  (SELECT count(DISTINCT f.user_id) FROM forecasts f JOIN props p ON p.id = f.prop_id WHERE p.competition_id = c.id AND `+notByTest("f.user_id")+`) AS forecasters
FROM competitions AS c
ORDER BY c.created_at DESC, c.id DESC`)
	if err != nil {
		return nil, fmt.Errorf("counting per competition: %w", err)
	}
	out, err := collect(rows, func(row pgx.Row) (CompetitionFigures, error) {
		var c CompetitionFigures
		err := row.Scan(&c.ID, &c.Name, &c.IsPrivate, &c.ForecastsOpenDate, &c.ForecastsCloseDate, &c.EndDate,
			&c.Members, &c.Props, &c.Forecasts, &c.Forecasters)
		c.ForecastsOpenDate, c.ForecastsCloseDate, c.EndDate = utcPtr(c.ForecastsOpenDate), utcPtr(c.ForecastsCloseDate), utcPtr(c.EndDate)
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("counting per competition: %w", err)
	}
	return out, nil
}

func suggestionFigures(ctx context.Context, q db.Querier) (SuggestionFigures, error) {
	var f SuggestionFigures
	err := q.QueryRow(ctx, `
SELECT
  count(*) FILTER (WHERE status IS NULL),
  count(*) FILTER (WHERE status = 'accepted'),
  count(*) FILTER (WHERE status = 'rejected')
FROM suggested_props`).Scan(&f.Pending, &f.Accepted, &f.Rejected)
	if err != nil {
		return f, fmt.Errorf("counting suggestions: %w", err)
	}
	return f, nil
}

// optedOut counts, per type, the active users for whom it is not enabled:
// the old notificationEnabled() fragment, negated, one FILTER per type. The
// column list is built from fixed text; the type and default are
// parameters.
func optedOut(ctx context.Context, q db.Querier, types []OptOutType) ([]int64, error) {
	if len(types) == 0 {
		return []int64{}, nil
	}
	var a sqlArgs
	columns := make([]string, len(types))
	for i, t := range types {
		columns[i] = `count(*) FILTER (WHERE NOT coalesce((
    SELECT np.enabled FROM notification_preferences np
    WHERE np.user_id = users.id AND np.notification_type = ` + a.add(t.Type) + `
  ), ` + a.add(t.Default) + `::boolean))`
	}
	out := make([]int64, len(types))
	dest := make([]any, len(types))
	for i := range out {
		dest[i] = &out[i]
	}
	err := q.QueryRow(ctx, `SELECT `+strings.Join(columns, ",\n  ")+` FROM users WHERE users.deactivated_at IS NULL AND NOT users.is_test`, a.values...).Scan(dest...)
	if err != nil {
		return nil, fmt.Errorf("counting notification opt-outs: %w", err)
	}
	return out, nil
}

func scanSeries(rows pgx.Rows, what string) ([]PeriodCount, error) {
	out, err := collect(rows, func(row pgx.Row) (PeriodCount, error) {
		var p PeriodCount
		err := row.Scan(&p.Start, &p.Count)
		p.Start = utc(p.Start)
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return out, nil
}

// signupsByMonth is users created in each of the last `periods` UTC months,
// oldest first.
func signupsByMonth(ctx context.Context, q db.Querier, now time.Time, periods int) ([]PeriodCount, error) {
	rows, err := q.Query(ctx, `
WITH months AS (
  SELECT generate_series(
    date_trunc('month', $1::timestamptz AT TIME ZONE 'UTC') - ($2::int * interval '1 month'),
    date_trunc('month', $1::timestamptz AT TIME ZONE 'UTC'),
    interval '1 month'
  ) AS start
)
SELECT m.start AT TIME ZONE 'UTC' AS start, count(u.id) AS count
FROM months m
LEFT JOIN users u
  ON u.created_at >= m.start AT TIME ZONE 'UTC'
 AND u.created_at < (m.start + interval '1 month') AT TIME ZONE 'UTC'
 AND NOT u.is_test
GROUP BY m.start
ORDER BY m.start`, now, periods-1)
	if err != nil {
		return nil, fmt.Errorf("counting sign-ups by month: %w", err)
	}
	return scanSeries(rows, "counting sign-ups by month")
}

// forecastersByWeek is distinct users with a forecast created or last
// updated in each of the last `periods` UTC weeks (Monday start), oldest
// first.
func forecastersByWeek(ctx context.Context, q db.Querier, now time.Time, periods int) ([]PeriodCount, error) {
	rows, err := q.Query(ctx, `
WITH weeks AS (
  SELECT generate_series(
    date_trunc('week', $1::timestamptz AT TIME ZONE 'UTC') - ($2::int * interval '1 week'),
    date_trunc('week', $1::timestamptz AT TIME ZONE 'UTC'),
    interval '1 week'
  ) AS start
)
SELECT w.start AT TIME ZONE 'UTC' AS start, count(DISTINCT f.user_id) AS count
FROM weeks w
LEFT JOIN forecasts f
  ON ((f.created_at >= w.start AT TIME ZONE 'UTC'
       AND f.created_at < (w.start + interval '1 week') AT TIME ZONE 'UTC')
   OR (f.updated_at >= w.start AT TIME ZONE 'UTC'
       AND f.updated_at < (w.start + interval '1 week') AT TIME ZONE 'UTC'))
 AND `+notByTest("f.user_id")+`
GROUP BY w.start
ORDER BY w.start`, now, periods-1)
	if err != nil {
		return nil, fmt.Errorf("counting forecasters by week: %w", err)
	}
	return scanSeries(rows, "counting forecasters by week")
}

func activeFigures(ctx context.Context, q db.Querier, now time.Time) (ActiveFigures, error) {
	var f ActiveFigures
	err := q.QueryRow(ctx, `
SELECT
  count(DISTINCT a.user_id) FILTER (WHERE a.day = t.today),
  count(DISTINCT a.user_id) FILTER (WHERE a.day > t.today - 7),
  count(DISTINCT a.user_id),
  count(DISTINCT a.user_id) FILTER (WHERE u.deactivated_at IS NULL)
FROM user_active_days a
JOIN users u ON u.id = a.user_id,
  (SELECT ($1::timestamptz AT TIME ZONE 'UTC')::date AS today) t
WHERE a.day > t.today - 30 AND a.day <= t.today AND NOT u.is_test`, now).Scan(&f.Today, &f.Last7Days, &f.Last30Days, &f.Last30DaysStillActive)
	if err != nil {
		return f, fmt.Errorf("counting active users: %w", err)
	}
	return f, nil
}

// activeSeries is distinct active users per UTC period for the last
// `periods` periods ending with the current one, oldest first. unit is one
// of day, week, month (fixed text from this package, never input).
func activeSeries(ctx context.Context, q db.Querier, now time.Time, unit string, periods int) ([]PeriodCount, error) {
	switch unit {
	case "day", "week", "month":
	default:
		return nil, fmt.Errorf("active series: unknown unit %q", unit)
	}
	step := `interval '1 ` + unit + `'`
	rows, err := q.Query(ctx, `
WITH periods AS (
  SELECT generate_series(
    date_trunc('`+unit+`', $1::timestamptz AT TIME ZONE 'UTC') - ($2::int * `+step+`),
    date_trunc('`+unit+`', $1::timestamptz AT TIME ZONE 'UTC'),
    `+step+`
  ) AS start
)
SELECT p.start AT TIME ZONE 'UTC' AS start, count(DISTINCT a.user_id) AS count
FROM periods p
LEFT JOIN user_active_days a
  ON a.day >= p.start::date
 AND a.day < (p.start + `+step+`)::date
 AND `+notByTest("a.user_id")+`
GROUP BY p.start
ORDER BY p.start`, now, periods-1)
	if err != nil {
		return nil, fmt.Errorf("counting active users by %s: %w", unit, err)
	}
	return scanSeries(rows, "counting active users by "+unit)
}
