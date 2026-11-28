package ops

import "github.com/eswan18/haruspex/api/internal/store"

// visibility turns the caller's view into the store's filter. It is the one
// place the view is read (lib/core/views.ts): every read that has a view
// (API.md section 1.5: listing competitions, listing props, reading one prop)
// passes its result to the store function and applies nothing else.
//
// "rls" narrows nothing. "member" drops private competitions the caller has
// no membership row in and personal props that are not the caller's; for an
// anonymous caller that leaves public competitions only. The two differ only
// for a site admin, whom row-level security shows everything.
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
