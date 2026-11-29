package ops

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

// Suggested props (E36 to E39, A/suggested-props.ts and
// C/listSuggestedProps). A reader can suggest; only site admins can read a
// suggestion back (not even its author can) or decide it. The lifecycle is
// operations.md section 3.7: pending (status null) to accepted or rejected
// and back, any transition allowed, each decision stamping the latest
// decider. Accepting does not create a prop.

// ListSuggestedProps returns every suggestion, pending and decided
// together, in no particular order (E36, A/getSuggestedProps over
// C/listSuggestedProps). Site admins only: the check is made here, before
// the query, as the core function made it; row-level security would return
// nothing to anyone else anyway.
func (s *Service) ListSuggestedProps(ctx context.Context, caller *Caller) ([]VSuggestedProp, error) {
	const operation = "getSuggestedProps"
	if !caller.IsAdmin() {
		return nil, Unauthorized("Only admins can view suggested props")
	}
	var rows []store.VSuggestedProp
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		rows, err = store.ListSuggestedProps(ctx, tx)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve suggested props", err)
	}
	out := make([]VSuggestedProp, 0, len(rows))
	for _, r := range rows {
		out = append(out, vSuggestedPropFromRow(r))
	}
	return out, nil
}

// GetSuggestedProp returns one suggestion, or nil when there is none (E37,
// A/getSuggestedPropById: the contract's 200 null). Site admins only, with
// the list's refusal. It seeds the new-prop form from an accepted
// suggestion.
func (s *Service) GetSuggestedProp(ctx context.Context, caller *Caller, id int64) (*VSuggestedProp, error) {
	const operation = "getSuggestedPropById"
	if !caller.IsAdmin() {
		return nil, Unauthorized("Only admins can view suggested props")
	}
	var row *store.VSuggestedProp
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		var err error
		row, err = store.GetSuggestedProp(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve the suggestion", err)
	}
	if row == nil {
		return nil, nil
	}
	out := vSuggestedPropFromRow(*row)
	return &out, nil
}

// CreateSuggestedProp stores the caller's suggestion, trimmed and undecided
// (E38, A/createSuggestedProp). Signed in only. rules.CheckSuggestion applies
// the old limits and reports the first failure only, as the error's message
// and as the one field error.
//
// The suggester comes from the session; status and the decision cannot ride
// in. The insert has no RETURNING (see store.InsertSuggestedProp).
func (s *Service) CreateSuggestedProp(ctx context.Context, caller *Caller, in SuggestedPropCreate) error {
	const operation = "createSuggestedProp"
	id, ok := caller.UserID()
	if !ok {
		return Unauthorized("You must be logged in")
	}
	checked, err := rules.CheckSuggestion(in.Prop, in.Notes)
	if err != nil {
		var ve *rules.ValidationError
		if errors.As(err, &ve) {
			return ValidationFields(ve.Message, map[string][]string{ve.Field: {ve.Message}})
		}
		return s.failure(ctx, operation, "Failed to create suggested prop", err)
	}
	err = s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		return store.InsertSuggestedProp(ctx, tx, id, checked.Prop, checked.Notes)
	})
	if err != nil {
		return s.failure(ctx, operation, "Failed to create suggested prop", err)
	}
	return nil
}

// SetSuggestedPropStatus decides or reopens a suggestion (E39,
// A/setSuggestedPropStatus). Site admins only. A decision stamps decided_by
// with the caller (never the request) and decided_at with the application's
// clock; nil reopens it and clears both, as suggested_props_decision_check
// requires.
//
// TRAPS, reproduced: the status is not validated (the CHECK refuses anything
// else: DATABASE_ERROR), and the row count is not checked (an unknown id is
// a success that changes nothing).
func (s *Service) SetSuggestedPropStatus(ctx context.Context, caller *Caller, id int64, in SuggestedPropStatusUpdate) error {
	const operation = "setSuggestedPropStatus"
	if !caller.IsAdmin() {
		return Unauthorized("Only admins can review suggested props")
	}
	var (
		status    *string
		decidedBy *int64
		decidedAt *time.Time
	)
	if in.Status != nil {
		st, by, at := string(*in.Status), caller.User.ID, s.now()
		status, decidedBy, decidedAt = &st, &by, &at
	}
	err := s.withRLS(ctx, caller, func(tx pgx.Tx) error {
		_, err := store.SetSuggestedPropStatus(ctx, tx, id, status, decidedBy, decidedAt)
		return err
	})
	if err != nil {
		return s.failure(ctx, operation, "Failed to update the suggestion", err)
	}
	return nil
}
