package ops

import (
	"time"

	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

func init() {
	registerTypes("3.4 Props and options",
		VProp{}, PropOptionSummary{}, PropWithOptions{}, PropWithUserForecast{},
		PropCreate{}, PropUpdate{}, PropOptionsUpdate{}, PropOptionLabel{})
}

// VProp is a v_props row.
type VProp struct {
	PropID    int64    `json:"prop_id"`
	PropText  string   `json:"prop_text"`
	PropNotes *string  `json:"prop_notes"`
	PropKind  PropKind `json:"prop_kind"`
	// PropUserID is set for a personal prop: its owner.
	PropUserID            *int64     `json:"prop_user_id"`
	PropForecastsDueDate  *time.Time `json:"prop_forecasts_due_date"`
	PropResolutionDueDate *time.Time `json:"prop_resolution_due_date"`
	PropCreatedByUserID   *int64     `json:"prop_created_by_user_id"`
	CategoryID            *int64     `json:"category_id"`
	CategoryName          *string    `json:"category_name"`
	CompetitionID         *int64     `json:"competition_id"`
	CompetitionName       *string    `json:"competition_name"`
	CompetitionIsPrivate  *bool      `json:"competition_is_private"`
	// CompetitionForecastsCloseDate is the EFFECTIVE forecast deadline:
	// COALESCE(the prop's own, the competition's), despite the name.
	CompetitionForecastsCloseDate *time.Time `json:"competition_forecasts_close_date"`
	CompetitionForecastsOpenDate  *time.Time `json:"competition_forecasts_open_date"`
	// ResolutionID is non-null once the prop is settled, by an answer or a
	// void.
	ResolutionID     *int64  `json:"resolution_id"`
	Resolution       *bool   `json:"resolution"`
	ResolutionUserID *int64  `json:"resolution_user_id"`
	ResolutionNotes  *string `json:"resolution_notes"`
	ResolutionVoided *bool   `json:"resolution_voided"`
}

// PropOptionSummary is one option of a choice prop. Which user
// UserForecast belongs to is stated per endpoint.
type PropOptionSummary struct {
	OptionID int64  `json:"option_id"`
	Text     string `json:"text"`
	Position int    `json:"position"`
	// Outcome is null until the prop is resolved, and for a void.
	Outcome      *bool    `json:"outcome"`
	UserForecast *float64 `json:"user_forecast"`
	// CommunityAverage is the mean over everyone's forecasts. Except for a
	// site admin it is null until forecasting closes or the prop is settled.
	CommunityAverage *float64 `json:"community_average"`
}

// PropWithOptions is a prop with its options (E15); [] for a binary prop.
type PropWithOptions struct {
	VProp
	Options []PropOptionSummary `json:"options"`
}

// PropWithUserForecast is a prop with one user's forecast and the community
// average (E25).
type PropWithUserForecast struct {
	VProp
	// UserForecast is null for a choice prop and when not forecast.
	UserForecast *float64 `json:"user_forecast"`
	// UserForecastID is set for both kinds: the "has forecast" test. For
	// another user both are null while their forecast is held back.
	UserForecastID *int64 `json:"user_forecast_id"`
	// CommunityAverage is null for a choice prop, and held back as the
	// options' averages are.
	CommunityAverage *float64            `json:"community_average"`
	Options          []PropOptionSummary `json:"options"`
}

// PropCreate is the body of E16. There is no owner or author member: a
// personal prop is the caller's, and the author is always the caller.
//
// Text is required of a client, but the decoder lets it be absent, because
// a missing text is the field error "Proposition text must be at least 8
// characters long", as it always was, and not a malformed body. Kind tells
// absent (binary) from present, so that any present value outside the
// enum, the empty string included, is the field error.
type PropCreate struct {
	Text              string             `json:"text,omitempty" ts:"required"`
	Kind              Optional[PropKind] `json:"kind,omitempty" ts:"nonnull"`
	CategoryID        *int64             `json:"category_id,omitempty"`
	Notes             *string            `json:"notes,omitempty"`
	CompetitionID     *int64             `json:"competition_id,omitempty"`
	Personal          bool               `json:"personal,omitempty"`
	ForecastsDueDate  *time.Time         `json:"forecasts_due_date,omitempty"`
	ResolutionDueDate *time.Time         `json:"resolution_due_date,omitempty"`
	// Options are a choice prop's labels in display order.
	Options       []string `json:"options,omitempty"`
	NotifyMembers bool     `json:"notify_members,omitempty"`
}

// PropUpdate is the body of E17, with PATCH semantics: absent leaves the
// column alone, null writes NULL. kind is deliberately not a member; a body
// that has one is refused (the operation is told the body's member names).
type PropUpdate struct {
	Text              Optional[string]    `json:"text,omitempty" ts:"nonnull"`
	Notes             Optional[string]    `json:"notes,omitempty"`
	CategoryID        Optional[int64]     `json:"category_id,omitempty"`
	CompetitionID     Optional[int64]     `json:"competition_id,omitempty"`
	ForecastsDueDate  Optional[time.Time] `json:"forecasts_due_date,omitempty"`
	ResolutionDueDate Optional[time.Time] `json:"resolution_due_date,omitempty"`
}

// PropOptionsUpdate is the body of E19.
type PropOptionsUpdate struct {
	Options []PropOptionLabel `json:"options"`
}

// PropOptionLabel is one option's new label (E19).
type PropOptionLabel struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
}

func vPropFromRow(r store.VProp) VProp {
	return VProp{
		PropID: r.PropID, PropText: r.PropText, PropNotes: r.PropNotes, PropKind: PropKind(r.PropKind),
		PropUserID: r.PropUserID, PropForecastsDueDate: r.PropForecastsDueDate, PropResolutionDueDate: r.PropResolutionDueDate,
		PropCreatedByUserID: r.PropCreatedByUserID, CategoryID: r.CategoryID, CategoryName: r.CategoryName,
		CompetitionID: r.CompetitionID, CompetitionName: r.CompetitionName, CompetitionIsPrivate: r.CompetitionIsPrivate,
		CompetitionForecastsCloseDate: r.CompetitionForecastsCloseDate, CompetitionForecastsOpenDate: r.CompetitionForecastsOpenDate,
		ResolutionID: r.ResolutionID, Resolution: r.Resolution, ResolutionUserID: r.ResolutionUserID,
		ResolutionNotes: r.ResolutionNotes, ResolutionVoided: r.ResolutionVoided,
	}
}

// optionSummaries converts rules' summaries to the wire type; never nil.
func optionSummaries(in []rules.PropOptionSummary) []PropOptionSummary {
	out := make([]PropOptionSummary, 0, len(in))
	for _, o := range in {
		out = append(out, PropOptionSummary{
			OptionID: o.OptionID, Text: o.Text, Position: o.Position, Outcome: o.Outcome,
			UserForecast: o.UserForecast, CommunityAverage: o.CommunityAverage,
		})
	}
	return out
}
