package ops

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/eswan18/haruspex/api/internal/store"
)

// Users and site administration (E31 to E34, E57, A/users.ts). users has no
// row-level security, so everything here runs on the bare pool with no
// transaction and no current user, as the old code used the bare db handle;
// the checks below are the only gate. An impersonating admin is not an
// admin (Caller.IsAdmin), as before.

// ListUsers returns every user, deactivated ones included, with no limit
// (E31, A/getUsers). Site admins only: the directory carries everyone's
// email and identity subject. sort comes from ParseUserSort; its zero value
// adds no ORDER BY, as the old query had none.
func (s *Service) ListUsers(ctx context.Context, caller *Caller, sort UserSort) ([]VUser, error) {
	const operation = "getUsers"
	if !caller.IsAdmin() {
		return nil, Unauthorized("Only admins can view users")
	}
	rows, err := store.ListUsers(ctx, s.pool, sort.order)
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to fetch users", err)
	}
	out := make([]VUser, 0, len(rows))
	for _, r := range rows {
		out = append(out, vUserFromRow(r))
	}
	return out, nil
}

// GetUser returns one user, or nil when there is no such user (E32,
// A/getUserById: the old "success with undefined", the contract's 200 null).
//
// TRAP, reproduced: site admins only, even for a non-admin asking about
// themselves (they have E51).
func (s *Service) GetUser(ctx context.Context, caller *Caller, id int64) (*VUser, error) {
	const operation = "getUserById"
	if !caller.IsAdmin() {
		return nil, Unauthorized("Only admins can view user details")
	}
	return s.readUser(ctx, operation, id)
}

// readUser is getUserById's read, without the gate.
func (s *Service) readUser(ctx context.Context, operation string, id int64) (*VUser, error) {
	row, err := store.GetUser(ctx, s.pool, id)
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to fetch user details", err)
	}
	if row == nil {
		return nil, nil
	}
	out := vUserFromRow(*row)
	return &out, nil
}

// SetUserActive deactivates (deactivated_at = the application's clock) or
// reactivates (NULL) a user, then reads them back (E33, A/setUserActive).
// Signed in, then site admin, with two messages. A site admin may
// deactivate themself. Two statements on the bare pool, no transaction, as
// before.
//
// TRAPS, reproduced: the row count is not checked, and the read-back answers
// nil for an id that does not exist, so an unknown id is a success with no
// user (SURPRISE S8). A failed read-back is "Failed to fetch user details".
//
// Not reproduced: the old read-back went through getUserById, which read the
// session again; an admin who had just deactivated themself no longer had
// one, so the old app answered "Only admins can view user details" after the
// write had committed. The old test (which mocked the session) and the
// inventory both say success, and here the caller is resolved once per
// request: an admin deactivating themself gets their row back.
func (s *Service) SetUserActive(ctx context.Context, caller *Caller, id int64, in UserActiveUpdate) (*VUser, error) {
	const operation = "setUserActive"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in to modify user status")
	}
	if !caller.IsAdmin() {
		return nil, Unauthorized("Only admins can modify user status")
	}
	var at *time.Time
	if !in.Active {
		now := s.now()
		at = &now
	}
	if _, err := store.SetUserDeactivatedAt(ctx, s.pool, id, at); err != nil {
		return nil, s.failure(ctx, operation, "Failed to update user status", err)
	}
	return s.readUser(ctx, operation, id)
}

// SetUserIsTest marks a user as a test account, or as a person again, then
// reads them back (E57). Site admins only, themselves included. It is not the
// old app's, so it borrows setUserActive's messages; unlike that operation an
// unknown id is refused.
//
// The mark takes nothing away from the account: it can sign in, forecast and
// be scored as before. What it changes is who is counted (forecast progress,
// GetAdminStats) and who an announcement reaches.
func (s *Service) SetUserIsTest(ctx context.Context, caller *Caller, id int64, in UserTestUpdate) (*VUser, error) {
	const operation = "setUserIsTest"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in to modify user status")
	}
	if !caller.IsAdmin() {
		return nil, Unauthorized("Only admins can modify user status")
	}
	n, err := store.SetUserIsTest(ctx, s.pool, id, in.IsTest)
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to update user status", err)
	}
	if n == 0 {
		return nil, NotFound("User not found")
	}
	return s.readUser(ctx, operation, id)
}

// The members E34 lets a user change: name only. Email is not one of them
// (a security fix, not the old behaviour): notification mail goes to
// users.email, and it is otherwise set only from the identity provider's
// verified claims at sign-in, so a caller who could set it could point the
// mail at an address nobody verified. It is refused as every other member
// the caller may not set is.
var updatableUserMembers = map[string]bool{"name": true}

// UpdateUser changes the caller's own name (E34, A/updateUser; no caller in
// the old web UI). members are the body's raw member names, in document
// order, each once.
//
// The checks, in the old order:
//   - the caller must BE id: anonymous or anyone else is "You can only
//     update your own profile". TRAP, SURPRISE S9: site admins get no
//     exception.
//   - every member must be name, else the whole update is refused, naming
//     the others in JavaScript's property order (Object.keys): keys that are
//     array indices ("0", "17") first, ascending, then the rest in the order
//     they came. Deviation: the old code allowed email too; email (in any
//     spelling, since the names are compared exactly) is now refused here.
//   - the update. TRAP, SURPRISE S10: an empty body is not a no-op; the
//     empty SET is the generic DATABASE_ERROR "Failed to update user". The
//     name is not validated: an empty string is stored, a null is refused by
//     the NOT NULL column (DATABASE_ERROR).
//
// UserUpdate has no email member, so the refusal of email rests on the
// member check alone; the write takes the name and nothing else. (The old
// "A user with this email already exists", for a unique violation, went
// with it: name has no unique constraint.)
//
// The row count is not checked. Sign-in overwrites name when identity sends
// one, so this edit may not last.
func (s *Service) UpdateUser(ctx context.Context, caller *Caller, id int64, in UserUpdate, members []string) error {
	const operation = "updateUser"
	if self, ok := caller.UserID(); !ok || self != id {
		return Unauthorized("You can only update your own profile")
	}
	var refused []string
	for _, m := range jsPropertyOrder(members) {
		if !updatableUserMembers[m] {
			refused = append(refused, m)
		}
	}
	if len(refused) > 0 {
		return Validation("You cannot update the following fields: " + strings.Join(refused, ", "))
	}
	if _, err := store.UpdateUserProfile(ctx, s.pool, id, in.Name.column()); err != nil {
		// store.ErrNoColumns (an empty body) lands here too.
		return s.failure(ctx, operation, "Failed to update user", err)
	}
	return nil
}

// jsPropertyOrder is the order JavaScript's Object.keys gives an object's
// own string keys: those that are array indices (canonical decimal integers
// below 2^32 - 1) first, in ascending numeric order, then every other key in
// insertion order. names is in insertion (document) order.
func jsPropertyOrder(names []string) []string {
	var indices []string
	var others []string
	for _, n := range names {
		if isArrayIndex(n) {
			indices = append(indices, n)
		} else {
			others = append(others, n)
		}
	}
	sort.SliceStable(indices, func(i, j int) bool {
		a, _ := strconv.ParseUint(indices[i], 10, 64)
		b, _ := strconv.ParseUint(indices[j], 10, 64)
		return a < b
	})
	return append(indices, others...)
}

// isArrayIndex reports whether s is an ECMAScript array index: the canonical
// decimal form of an integer from 0 to 2^32 - 2.
func isArrayIndex(s string) bool {
	if s == "" || (len(s) > 1 && s[0] == '0') {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return err == nil && n < 1<<32-1
}
