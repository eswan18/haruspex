package mcp

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// SuggestionLister lists every suggested prop for the caller, the old core
// listSuggestedProps. It must refuse anyone but a site admin with
// ops.Unauthorized("Only admins can view suggested props") and fail with
// ops.Database("Failed to retrieve suggested props"); the tool shows either
// message as it is. The server uses SuggestionsFrom; tests may pass a fake.
type SuggestionLister func(ctx context.Context, caller *ops.Caller) ([]Suggestion, error)

// SuggestedPropsSource is the ops method list_suggested_props reads.
// *ops.Service satisfies it.
type SuggestedPropsSource interface {
	ListSuggestedProps(ctx context.Context, caller *ops.Caller) ([]ops.VSuggestedProp, error)
}

var _ SuggestedPropsSource = (*ops.Service)(nil)

// SuggestionsFrom is the lister over ops: every v_suggested_props row the
// operation returns, as the tool outputs it (NewSuggestion). The operation
// makes the site-admin check itself, and its refusal and failure pass
// through unchanged, so the tool shows the old core's two messages.
func SuggestionsFrom(src SuggestedPropsSource) SuggestionLister {
	return func(ctx context.Context, caller *ops.Caller) ([]Suggestion, error) {
		rows, err := src.ListSuggestedProps(ctx, caller)
		if err != nil {
			return nil, err
		}
		out := make([]Suggestion, 0, len(rows))
		for _, r := range rows {
			var status *string
			if r.Status != nil {
				s := string(*r.Status)
				status = &s
			}
			out = append(out, NewSuggestion(SuggestionRow{
				ID: r.ID, PropText: r.PropText, Notes: r.Notes, CreatedAt: r.CreatedAt,
				UserID: r.UserID, UserName: r.UserName, UserEmail: r.UserEmail,
				Status: status, DecidedAt: r.DecidedAt, DecidedByName: r.DecidedByName,
			}))
		}
		return out, nil
	}
}

// Suggestion is one suggested prop as list_suggested_props outputs it.
type Suggestion struct {
	ID          int64       `json:"id"`
	Text        string      `json:"text"`
	Notes       *string     `json:"notes"`
	SuggestedBy SuggestedBy `json:"suggested_by"`
	// SuggestedAt is when it was suggested, as toISOString.
	SuggestedAt string `json:"suggested_at"`
	// Status is "undecided", "accepted" or "rejected".
	Status    string  `json:"status"`
	DecidedAt *string `json:"decided_at"`
	// DecidedBy is the deciding admin's name, null when unknown.
	DecidedBy *string `json:"decided_by"`
}

// SuggestedBy is who suggested a prop.
type SuggestedBy struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// SuggestionRow is a v_suggested_props row, the input to NewSuggestion.
type SuggestionRow struct {
	ID        int64
	PropText  string
	Notes     *string
	CreatedAt time.Time
	UserID    int64
	UserName  string
	UserEmail string
	// Status is "accepted", "rejected", or nil for a pending suggestion.
	Status        *string
	DecidedAt     *time.Time
	DecidedByName *string
}

// NewSuggestion maps a row as the old tool did: the text is prop_text, the
// suggester is user_id/user_name/user_email, a null status is "undecided",
// the dates are toISOString, and decided_by is the decider's name.
func NewSuggestion(r SuggestionRow) Suggestion {
	status := "undecided"
	if r.Status != nil {
		status = *r.Status
	}
	return Suggestion{
		ID:          r.ID,
		Text:        r.PropText,
		Notes:       r.Notes,
		SuggestedBy: SuggestedBy{ID: r.UserID, Name: r.UserName, Email: r.UserEmail},
		SuggestedAt: *iso(&r.CreatedAt),
		Status:      status,
		DecidedAt:   iso(r.DecidedAt),
		DecidedBy:   r.DecidedByName,
	}
}

type suggestionsOutput struct {
	Suggestions []Suggestion `json:"suggestions"`
	Truncated   bool         `json:"truncated"`
}

// listSuggestedProps is the old listSuggestedPropsTool: the review queue
// (undecided) unless asked for another status or "all", newest first, then
// by id, cut to the limit. It is offered only to site admins, and the lister
// refuses anyone else as well.
func (t *tools) listSuggestedProps(ctx context.Context, args map[string]any) outcome {
	rows, err := t.h.suggestions(ctx, t.caller)
	if err != nil {
		return fail(errorText(err, "Failed to retrieve suggested props"))
	}
	wanted, ok := argString(args, "status")
	if !ok {
		wanted = "undecided"
	}
	limit := limitArg(args)
	matching := make([]Suggestion, 0, len(rows))
	for _, s := range rows {
		if wanted == "all" || s.Status == wanted {
			matching = append(matching, s)
		}
	}
	// The old sort compared the ISO strings, which for these dates is the
	// same as comparing the instants.
	slices.SortStableFunc(matching, func(a, b Suggestion) int {
		return cmp.Or(cmp.Compare(b.SuggestedAt, a.SuggestedAt), cmp.Compare(b.ID, a.ID))
	})
	suggestions := matching[:min(limit, len(matching))]
	label := wanted + " "
	if wanted == "all" {
		label = ""
	}
	summary := fmt.Sprintf("%d %ssuggestion(s)", len(suggestions), label)
	if len(matching) > len(suggestions) {
		summary += fmt.Sprintf(" of %d", len(matching))
	}
	return succeed(suggestionsOutput{Suggestions: suggestions, Truncated: len(matching) > len(suggestions)}, summary)
}
