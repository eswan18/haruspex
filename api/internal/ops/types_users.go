package ops

import (
	"time"

	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

func init() {
	registerTypes("3.8 Users and stats",
		VUser{}, UserActiveUpdate{}, UserTestUpdate{}, UserUpdate{},
		AdminStats{}, UserCounts{}, ForecastCounts{}, PropCounts{}, CompetitionsStats{}, CompetitionStats{},
		SuggestionCounts{}, NotificationOptOut{}, ActiveUserStats{}, PeriodCount{})
}

// VUser is a v_users row (E31, E32, E33, E57; and E51's user, which auth writes
// with the same members). Returned only to the user themself and to site
// admins.
type VUser struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Email         string     `json:"email"`
	IsAdmin       bool       `json:"is_admin"`
	DeactivatedAt *time.Time `json:"deactivated_at"`
	IDPUserID     *string    `json:"idp_user_id"`
	Username      *string    `json:"username"`
	PictureURL    *string    `json:"picture_url"`
	// IsTest marks a test account: left out of forecast progress, the Stats
	// page and announcements, and otherwise like any other.
	IsTest    bool      `json:"is_test"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// UserActiveUpdate is E33's body.
type UserActiveUpdate struct {
	Active bool `json:"active"`
}

// UserTestUpdate is E57's body.
type UserTestUpdate struct {
	IsTest bool `json:"is_test"`
}

// UserUpdate is E34's body: the caller's own name, optional and not
// validated. Any other member refuses the whole update, email included (it
// is set only from the identity provider's verified claims); that check
// needs the raw member names, which the handler passes alongside. A null
// name reaches the database as NULL (the column refuses it: DATABASE_ERROR),
// as before.
type UserUpdate struct {
	Name Optional[string] `json:"name,omitempty" ts:"nonnull"`
}

// UserSort is an order for E31 taken from the allow-list of API.md section
// 1.6. Only ParseUserSort makes a non-zero one; the zero value is "order
// unspecified".
type UserSort struct {
	order store.UserOrder
}

// ParseUserSort checks E31's sort and order parameters against the
// allow-list. An empty sort is "order unspecified", whatever order says; an
// empty order is ascending. It reports false for an unknown key or order,
// which the handler answers with the generic "Unknown sort key".
func ParseUserSort(sort, order string) (UserSort, bool) {
	o, ok := store.ParseUserOrder(sort, order)
	return UserSort{order: o}, ok
}

// AdminStats is E35's result (the old loadAdminStats, renamed to
// snake_case). Every month, week and day is UTC. Test accounts are in none of
// the figures; the competition props and suggestions they wrote are counted.
type AdminStats struct {
	AsOf         time.Time         `json:"as_of"`
	Users        UserCounts        `json:"users"`
	Forecasts    ForecastCounts    `json:"forecasts"`
	Props        PropCounts        `json:"props"`
	Competitions CompetitionsStats `json:"competitions"`
	Suggestions  SuggestionCounts  `json:"suggestions"`
	// Notifications has one row per OptionalNotificationType, in the
	// registry's order.
	Notifications []NotificationOptOut `json:"notifications"`
	ActiveUsers   ActiveUserStats      `json:"active_users"`
	// SignupsByMonth is 12 UTC months, oldest first.
	SignupsByMonth []PeriodCount `json:"signups_by_month"`
	// ForecastersByWeek is 12 UTC weeks (Monday start), oldest first:
	// distinct people with a forecast created or last changed that week.
	ForecastersByWeek []PeriodCount `json:"forecasters_by_week"`
}

// UserCounts are E35's user figures.
type UserCounts struct {
	Active       int64 `json:"active"`
	Deactivated  int64 `json:"deactivated"`
	NewThisMonth int64 `json:"new_this_month"`
	NewLastMonth int64 `json:"new_last_month"`
}

// ForecastCounts are E35's forecast figures.
type ForecastCounts struct {
	Total     int64 `json:"total"`
	Last7Days int64 `json:"last_7_days"`
}

// PropCounts are E35's prop figures. Personal counts every prop with no
// competition, ownerless ones included (a quirk kept).
type PropCounts struct {
	InCompetitions int64 `json:"in_competitions"`
	Personal       int64 `json:"personal"`
}

// CompetitionsStats are E35's competition figures. TakingForecasts counts
// the rows in the "open" state, which includes every private competition.
type CompetitionsStats struct {
	Total           int64 `json:"total"`
	TakingForecasts int64 `json:"taking_forecasts"`
	// Rows is ordered created_at DESC, id DESC.
	Rows []CompetitionStats `json:"rows"`
}

// CompetitionStats is one competition on the Stats page (rules'
// BuildCompetitionStats).
type CompetitionStats struct {
	ID    int64       `json:"id"`
	Name  string      `json:"name"`
	State SeasonState `json:"state"`
	// Members is null for a public competition, which has none.
	Members     *int64 `json:"members"`
	Forecasters int64  `json:"forecasters"`
	Props       int64  `json:"props"`
	Forecasts   int64  `json:"forecasts"`
	// Complete is null when the denominator is zero; it is not capped at 1.
	Complete *float64 `json:"complete"`
}

// SuggestionCounts count suggestions by status.
type SuggestionCounts struct {
	Pending  int64 `json:"pending"`
	Accepted int64 `json:"accepted"`
	Rejected int64 `json:"rejected"`
}

// NotificationOptOut is one optional type with its registry label and
// description, and how many active users do not get it.
type NotificationOptOut struct {
	Type        OptionalNotificationType `json:"type"`
	Label       string                   `json:"label"`
	Description string                   `json:"description"`
	Off         int64                    `json:"off"`
}

// ActiveUserStats are distinct users with a recorded active day in each
// window. Every series is oldest first.
type ActiveUserStats struct {
	Today     int64 `json:"today"`
	Last7Days int64 `json:"last_7_days"`
	// Last30Days keeps everyone active then; Last30DaysStillActive only
	// accounts not since deactivated.
	Last30Days            int64 `json:"last_30_days"`
	Last30DaysStillActive int64 `json:"last_30_days_still_active"`
	// Daily is the last 30 UTC days.
	Daily []PeriodCount `json:"daily"`
	// Weekly is the last 26 UTC weeks (Monday start).
	Weekly []PeriodCount `json:"weekly"`
	// Monthly is the last 12 UTC months.
	Monthly []PeriodCount `json:"monthly"`
}

// PeriodCount is one bucket of a series.
type PeriodCount struct {
	// Start is the first instant of the UTC period.
	Start time.Time `json:"start"`
	Count int64     `json:"count"`
}

func vUserFromRow(r store.VUser) VUser {
	return VUser{
		ID: r.ID, Name: r.Name, Email: r.Email, IsAdmin: r.IsAdmin, DeactivatedAt: r.DeactivatedAt,
		IDPUserID: r.IDPUserID, Username: r.Username, PictureURL: r.PictureURL, IsTest: r.IsTest,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func competitionStatsFrom(c rules.CompetitionStats) CompetitionStats {
	return CompetitionStats{
		ID: c.ID, Name: c.Name, State: SeasonState(c.State), Members: c.Members,
		Forecasters: c.Forecasters, Props: c.Props, Forecasts: c.Forecasts, Complete: c.Complete,
	}
}

func periodCounts(rows []store.PeriodCount) []PeriodCount {
	out := make([]PeriodCount, len(rows))
	for i, r := range rows {
		out[i] = PeriodCount{Start: r.Start, Count: r.Count}
	}
	return out
}
