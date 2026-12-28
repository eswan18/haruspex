package ops

import (
	"slices"
	"time"
)

// View says how much of what row-level security allows an operation should
// return (lib/core/views.ts). The two differ only for site admins.
type View string

const (
	// ViewRLS is whatever row-level security lets the caller see. For a site
	// admin that is everything. The web UI uses it. It is the zero value's
	// meaning too: an empty View is treated as ViewRLS.
	ViewRLS View = "rls"
	// ViewMember narrows ViewRLS to what the caller is part of: their own
	// personal props, and private competitions they are a member of. MCP
	// tools and bearer-token API callers use it, so an agent acting for an
	// admin does not surface what the admin merely could see.
	ViewMember View = "member"
)

// The two scopes identity issues for bearer tokens.
const (
	ScopeRead  = "haruspex:read"
	ScopeWrite = "haruspex:write"
)

// User is a row of v_users: everything an operation needs to know about a
// person. Integer ids are int64 in Go although the columns are int4.
type User struct {
	ID            int64
	Name          string
	Email         string
	IsAdmin       bool
	DeactivatedAt *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
	// IDPUserID is the identity provider's subject (a UUID), nil for rows
	// that predate identity sign-in.
	IDPUserID  *string
	Username   *string
	PictureURL *string
	// IsTest marks a test account. It changes nothing about what the user
	// may do or see; admin reports and announcements leave them out.
	IsTest bool
}

// Deactivated reports whether the account is switched off. Nothing in the
// database checks this; application code must.
func (u User) Deactivated() bool { return u.DeactivatedAt != nil }

// Caller is who is acting. A nil *Caller is anonymous, and so is the zero
// value; every method is safe on nil.
//
// User is the EFFECTIVE user: while an admin impersonates someone, User is
// the impersonated person (so row-level security and every rule see them) and
// Impersonator is the admin. Only the active-day recorder looks at the real
// user.
type Caller struct {
	User User
	// Impersonator is the site admin really signed in, or nil.
	Impersonator *User
	// View is how wide reads are. Empty means ViewRLS.
	View View
	// Bearer is true when the caller authenticated with an Authorization
	// bearer token (MCP or the user-facing API) and not a session cookie.
	Bearer bool
	// Scopes are the scopes granted to a bearer token. Unused for sessions.
	Scopes []string
}

// Anonymous reports whether nobody is signed in.
func (c *Caller) Anonymous() bool { return c == nil || c.User.ID == 0 }

// UserID returns the effective user's id, or false when anonymous. Pass the
// result to db.User or db.Nobody.
func (c *Caller) UserID() (int64, bool) {
	if c.Anonymous() {
		return 0, false
	}
	return c.User.ID, true
}

// IsAdmin reports whether the effective user is a site admin. It is false
// while impersonating, because only non-admins can be impersonated.
func (c *Caller) IsAdmin() bool { return !c.Anonymous() && c.User.IsAdmin }

// Impersonated reports whether an admin is acting as this user.
func (c *Caller) Impersonated() bool { return c != nil && c.Impersonator != nil }

// RealUser returns the person actually signed in: the impersonating admin
// when there is one, otherwise the user. False when anonymous.
func (c *Caller) RealUser() (User, bool) {
	if c.Anonymous() {
		return User{}, false
	}
	if c.Impersonator != nil {
		return *c.Impersonator, true
	}
	return c.User, true
}

// EffectiveView returns the caller's view, defaulting to ViewRLS.
func (c *Caller) EffectiveView() View {
	if c == nil || c.View == "" {
		return ViewRLS
	}
	return c.View
}

// HasScope reports whether the caller may use something needing scope. A
// session (non-bearer) caller is not limited by scopes, so it is always true
// for them; whether they are signed in at all is a separate question.
func (c *Caller) HasScope(scope string) bool {
	if c == nil || !c.Bearer {
		return true
	}
	return slices.Contains(c.Scopes, scope)
}
