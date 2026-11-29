package ops

import (
	"time"

	"github.com/eswan18/haruspex/api/internal/store"
)

func init() {
	registerTypes("3.5 Forecasts",
		VForecast{}, ForecastWithOptions{}, ForecastCreate{}, ForecastUpdate{}, ChoiceForecastSave{}, OptionProbability{})
}

// VForecast is a v_forecasts row.
type VForecast struct {
	ForecastID int64 `json:"forecast_id"`
	// Forecast is null for a choice prop.
	Forecast              *float64   `json:"forecast"`
	ForecastCreatedAt     time.Time  `json:"forecast_created_at"`
	ForecastUpdatedAt     time.Time  `json:"forecast_updated_at"`
	UserID                int64      `json:"user_id"`
	UserName              string     `json:"user_name"`
	PropID                int64      `json:"prop_id"`
	PropText              string     `json:"prop_text"`
	PropNotes             *string    `json:"prop_notes"`
	PropKind              PropKind   `json:"prop_kind"`
	PropUserID            *int64     `json:"prop_user_id"`
	PropForecastsDueDate  *time.Time `json:"prop_forecasts_due_date"`
	PropResolutionDueDate *time.Time `json:"prop_resolution_due_date"`
	PropCreatedByUserID   *int64     `json:"prop_created_by_user_id"`
	CategoryID            *int64     `json:"category_id"`
	CategoryName          *string    `json:"category_name"`
	CompetitionID         *int64     `json:"competition_id"`
	CompetitionName       *string    `json:"competition_name"`
	CompetitionIsPrivate  *bool      `json:"competition_is_private"`
	// CompetitionForecastsCloseDate is the EFFECTIVE forecast deadline, as
	// on VProp.
	CompetitionForecastsCloseDate *time.Time `json:"competition_forecasts_close_date"`
	CompetitionForecastsOpenDate  *time.Time `json:"competition_forecasts_open_date"`
	ResolutionID                  *int64     `json:"resolution_id"`
	Resolution                    *bool      `json:"resolution"`
	ResolutionUserID              *int64     `json:"resolution_user_id"`
	ResolutionNotes               *string    `json:"resolution_notes"`
	ResolutionCreatedAt           *time.Time `json:"resolution_created_at"`
	ResolutionUpdatedAt           *time.Time `json:"resolution_updated_at"`
	ResolutionVoided              *bool      `json:"resolution_voided"`
	// Score is the view's: 0 to 1, lower is better; null while unresolved
	// and for a void.
	Score *float64 `json:"score"`
}

// ForecastWithOptions is a forecast with its prop's options (E26).
type ForecastWithOptions struct {
	VForecast
	Options []PropOptionSummary `json:"options"`
}

// ForecastCreate is the body of E21. There is no user member: the forecast
// is the caller's. The value is not range-checked here; the database
// decides.
type ForecastCreate struct {
	PropID   int64   `json:"prop_id"`
	Forecast float64 `json:"forecast"`
}

// ForecastUpdate is the body of E22, which must have exactly this one
// member (the operation is told the body's member names): a client must
// send it, although {} is let through the decoder so that the operation
// refuses it as before ("Unauthorized"). A null reaches the database as
// NULL and is refused there, as before.
type ForecastUpdate struct {
	Forecast Optional[float64] `json:"forecast,omitempty" ts:"nonnull,required"`
}

// ChoiceForecastSave is the body of E23.
type ChoiceForecastSave struct {
	Probabilities []OptionProbability `json:"probabilities"`
}

// OptionProbability is one option's probability in a choice forecast.
type OptionProbability struct {
	OptionID    int64   `json:"option_id"`
	Probability float64 `json:"probability"`
}

// ForecastFilter is E20's query. Every set part is ANDed.
type ForecastFilter struct {
	// UserID is the forecaster: any user, not only the caller.
	UserID *int64
	// Competition is an id, or null for props with no competition.
	Competition *NullableID
	PropID      *int64
	// Resolution, when non-nil, keeps rows whose yes/no answer is one of the
	// values; a nil element stands for NULL. TRAP: it is the boolean header
	// column, so resolved choice props and voids count as NULL. A non-nil
	// empty list matches nothing, as before.
	Resolution []*bool
	// Sort is the order, from ParseForecastSort; the zero value is "order
	// unspecified".
	Sort ForecastSort
}

// ForecastSort is an order for E20 taken from the allow-list of API.md
// section 1.6. Only ParseForecastSort makes a non-zero one.
type ForecastSort struct {
	order store.ForecastOrder
}

// ParseForecastSort checks E20's sort and order parameters against the
// allow-list. An empty sort is "order unspecified", whatever order says; an
// empty order is ascending. It reports false for an unknown key or order,
// which the handler answers with the generic "Unknown sort key".
func ParseForecastSort(sort, order string) (ForecastSort, bool) {
	o, ok := store.ParseForecastOrder(sort, order)
	return ForecastSort{order: o}, ok
}

func vForecastFromRow(r store.VForecast) VForecast {
	return VForecast{
		ForecastID: r.ForecastID, Forecast: r.Forecast, ForecastCreatedAt: r.ForecastCreatedAt, ForecastUpdatedAt: r.ForecastUpdatedAt,
		UserID: r.UserID, UserName: r.UserName, PropID: r.PropID, PropText: r.PropText, PropNotes: r.PropNotes,
		PropKind: PropKind(r.PropKind), PropUserID: r.PropUserID, PropForecastsDueDate: r.PropForecastsDueDate,
		PropResolutionDueDate: r.PropResolutionDueDate, PropCreatedByUserID: r.PropCreatedByUserID,
		CategoryID: r.CategoryID, CategoryName: r.CategoryName, CompetitionID: r.CompetitionID, CompetitionName: r.CompetitionName,
		CompetitionIsPrivate: r.CompetitionIsPrivate, CompetitionForecastsCloseDate: r.CompetitionForecastsCloseDate,
		CompetitionForecastsOpenDate: r.CompetitionForecastsOpenDate, ResolutionID: r.ResolutionID, Resolution: r.Resolution,
		ResolutionUserID: r.ResolutionUserID, ResolutionNotes: r.ResolutionNotes, ResolutionCreatedAt: r.ResolutionCreatedAt,
		ResolutionUpdatedAt: r.ResolutionUpdatedAt, ResolutionVoided: r.ResolutionVoided, Score: r.Score,
	}
}
