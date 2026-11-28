package ops

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/haruspex/api/internal/store"
)

// visibility turns the caller's view into the store's filter. It is the one
// place the view is read (lib/core/views.ts).
//
// THE RULE. A caller in the "member" view (every bearer token: MCP and the
// user-facing API) sees only public competitions, private competitions its
// user has a membership row in, and personal props it owns, ON EVERY READ AND
// BEFORE EVERY WRITE, even when its user is a site admin. Something the view
// hides answers exactly as a missing one does for that operation, so the
// caller cannot tell hidden from missing. The "rls" view (browser sessions)
// narrows nothing: row-level security alone decides, as in the old app.
//
// The two views differ only for a site admin, whom row-level security shows
// everything; for an anonymous member-view caller what is left is the public
// competitions. A site admin's token keeps its site-admin powers over what
// the view shows (public competitions, private ones it belongs to) and over
// things with no competition or prop behind them (creating a competition).
//
// How an operation applies it: a read passes visibility(caller) to its store
// function, which adds the narrowing WHERE; an operation scoped to one
// competition calls competitionInView first, and one scoped to one prop calls
// propInView (props.go). The per-operation answers for a hidden target are in
// docs/rewrite/notes/operations.md.
func visibility(caller *Caller) store.Visibility {
	if caller.EffectiveView() != ViewMember {
		return store.Visibility{}
	}
	vis := store.Visibility{MemberView: true}
	if id, ok := caller.UserID(); ok {
		vis.UserID = &id
	}
	return vis
}

// noSuchCompetitionID is an id no competition has (ids are generated from
// 1). See competitionInView.
const noSuchCompetitionID int64 = -1

// competitionInView returns the id a competition-scoped operation must use:
// competitionID itself when the competition is in the caller's view, and
// noSuchCompetitionID when the member view hides it (or it does not exist).
// The operation then runs unchanged against that id, so a hidden competition
// answers what an unknown id answers BY CONSTRUCTION, in every branch and for
// every edge input: the same statements run, find nothing, and fail exactly
// where they would for an id that is not there (an empty list, a zero, a
// NOT_FOUND, a foreign-key DATABASE_ERROR, as the operation has it).
//
// In the rls view (browser sessions) it asks nothing and returns
// competitionID: row-level security alone decides, as before. Call it inside
// the operation's transaction, before any other statement.
func competitionInView(ctx context.Context, tx pgx.Tx, caller *Caller, competitionID int64) (int64, error) {
	vis := visibility(caller)
	if !vis.MemberView {
		return competitionID, nil
	}
	visible, err := store.CompetitionInView(ctx, tx, vis, competitionID)
	if err != nil {
		return 0, err
	}
	if !visible {
		return noSuchCompetitionID, nil
	}
	return competitionID, nil
}
