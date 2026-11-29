package ops

import (
	"time"

	"github.com/eswan18/haruspex/api/internal/store"
)

func init() {
	registerTypes("3.9 Suggested props", VSuggestedProp{}, SuggestedPropCreate{}, SuggestedPropStatusUpdate{})
}

// VSuggestedProp is a v_suggested_props row (E36, E37).
type VSuggestedProp struct {
	ID        int64     `json:"id"`
	PropText  string    `json:"prop_text"`
	Notes     *string   `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
	// UserID is the suggester.
	UserID    int64  `json:"user_id"`
	UserName  string `json:"user_name"`
	UserEmail string `json:"user_email"`
	// Status is null while the suggestion is pending.
	Status    *SuggestedPropStatus `json:"status"`
	DecidedAt *time.Time           `json:"decided_at"`
	// DecidedByName may be null on a decided suggestion.
	DecidedByName *string `json:"decided_by_name"`
}

// SuggestedPropCreate is E38's body. Both are trimmed; blank notes are no
// notes. The suggester is always the caller.
type SuggestedPropCreate struct {
	Prop  string  `json:"prop"`
	Notes *string `json:"notes,omitempty"`
}

// SuggestedPropStatusUpdate is E39's body. Status must be present; null
// reopens the suggestion. It is not validated: a string outside the enum is
// refused by the table's CHECK.
type SuggestedPropStatusUpdate struct {
	Status *SuggestedPropStatus `json:"status"`
}

func vSuggestedPropFromRow(r store.VSuggestedProp) VSuggestedProp {
	out := VSuggestedProp{
		ID: r.ID, PropText: r.PropText, Notes: r.Notes, CreatedAt: r.CreatedAt,
		UserID: r.UserID, UserName: r.UserName, UserEmail: r.UserEmail,
		DecidedAt: r.DecidedAt, DecidedByName: r.DecidedByName,
	}
	if r.Status != nil {
		status := SuggestedPropStatus(*r.Status)
		out.Status = &status
	}
	return out
}
