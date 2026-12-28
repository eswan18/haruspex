package ops_test

import (
	"slices"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Users (E31 to E34). Ports lib/db_actions/users.container.test.ts under its
// old names, the three SURPRISE tests character for character, plus "edits
// their own name" and "accepts a suggestion and deactivates and reactivates
// a user" from tests/integration/user-actions-rls.integration.test.ts. The
// old tests reached the database as its owner; users has no row-level
// security, so the answers are the same through app_user.

const (
	usViewUsers   = "Only admins can view users"
	usViewDetails = "Only admins can view user details"
	usLoggedIn    = "You must be logged in to modify user status"
	usModify      = "Only admins can modify user status"
	usOwnProfile  = "You can only update your own profile"
)

type usRow struct {
	Name          string
	Email         string
	IsAdmin       bool
	IDPUserID     *string
	DeactivatedAt *time.Time
}

func usRead(t *testing.T, d *testdb.DB, id int64) usRow {
	t.Helper()
	var r usRow
	if err := d.Owner.QueryRow(ctx, `SELECT name, email, is_admin, idp_user_id::text, deactivated_at FROM users WHERE id = $1`, id).
		Scan(&r.Name, &r.Email, &r.IsAdmin, &r.IDPUserID, &r.DeactivatedAt); err != nil {
		t.Fatal(err)
	}
	return r
}

func usIDs(list []ops.VUser, keep []int64) []int64 {
	var out []int64
	for _, u := range list {
		if slices.Contains(keep, u.ID) {
			out = append(out, u.ID)
		}
	}
	return out
}

func usSort(t *testing.T, sort, order string) ops.UserSort {
	t.Helper()
	s, ok := ops.ParseUserSort(sort, order)
	if !ok {
		t.Fatalf("ParseUserSort(%q, %q) refused", sort, order)
	}
	return s
}

func TestGetUsers(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("returns every user, with email and idp_user_id, to a site admin", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		other := d.CreateUser(t, testdb.UserOpts{})
		got, err := svc.ListUsers(ctx, caller(admin), ops.UserSort{})
		wantOK(t, err)
		if ids := usIDs(got, []int64{admin.ID, other.ID}); len(ids) != 2 {
			t.Fatalf("ours = %v", ids)
		}
		for _, u := range got {
			if u.ID != other.ID {
				continue
			}
			if u.Name != other.Name || u.Email != other.Email || u.IDPUserID == nil || *u.IDPUserID != other.IDPUserID ||
				u.IsAdmin || u.DeactivatedAt != nil || u.CreatedAt.Location() != time.UTC {
				t.Errorf("other = %+v", u)
			}
		}
	})

	t.Run("orders the result by the sort it is given", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		b := d.CreateUser(t, testdb.UserOpts{Name: "sort_b_x"})
		c := d.CreateUser(t, testdb.UserOpts{Name: "sort_c_x"})
		a := d.CreateUser(t, testdb.UserOpts{Name: "sort_a_x"})
		mine := []int64{a.ID, b.ID, c.ID}
		asc, err := svc.ListUsers(ctx, caller(admin), usSort(t, "name", "asc"))
		wantOK(t, err)
		desc, err := svc.ListUsers(ctx, caller(admin), usSort(t, "name", "desc"))
		wantOK(t, err)
		if got := usIDs(asc, mine); !slices.Equal(got, []int64{a.ID, b.ID, c.ID}) {
			t.Errorf("ascending = %v", got)
		}
		if got := usIDs(desc, mine); !slices.Equal(got, []int64{c.ID, b.ID, a.ID}) {
			t.Errorf("descending = %v", got)
		}
		// order defaults to ascending.
		dflt, err := svc.ListUsers(ctx, caller(admin), usSort(t, "name", ""))
		wantOK(t, err)
		if got := usIDs(dflt, mine); !slices.Equal(got, []int64{a.ID, b.ID, c.ID}) {
			t.Errorf("default order = %v", got)
		}
	})

	t.Run("the sort allow-list", func(t *testing.T) {
		for _, key := range []string{"id", "name", "email", "username", "is_admin", "created_at", "updated_at", "deactivated_at"} {
			for _, order := range []string{"", "asc", "desc"} {
				if _, ok := ops.ParseUserSort(key, order); !ok {
					t.Errorf("%s %s refused", key, order)
				}
			}
		}
		for _, bad := range [][2]string{{"idp_user_id", ""}, {"picture_url", ""}, {"name; DROP TABLE users", ""}, {"name", "up"}, {"NAME", ""}, {"name", "DESC"}} {
			if _, ok := ops.ParseUserSort(bad[0], bad[1]); ok {
				t.Errorf("%q %q accepted", bad[0], bad[1])
			}
		}
		// order without sort is ignored.
		if _, ok := ops.ParseUserSort("", "sideways"); !ok {
			t.Error("an order with no sort was refused")
		}
	})

	t.Run("refuses a signed-in non-admin and returns no rows", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		got, err := svc.ListUsers(ctx, caller(user), ops.UserSort{})
		opstest.WantError(t, err, ops.CodeUnauthorized, usViewUsers)
		if got != nil {
			t.Errorf("rows = %v", got)
		}
	})

	t.Run("refuses a signed-out caller the same way", func(t *testing.T) {
		_, err := svc.ListUsers(ctx, opstest.Anonymous, ops.UserSort{})
		opstest.WantError(t, err, ops.CodeUnauthorized, usViewUsers)
	})

	t.Run("an impersonating admin is refused: they are the target, who is not an admin", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		target := d.CreateUser(t, testdb.UserOpts{})
		_, err := svc.ListUsers(ctx, &ops.Caller{User: caller(target).User, Impersonator: &caller(admin).User}, ops.UserSort{})
		opstest.WantError(t, err, ops.CodeUnauthorized, usViewUsers)
	})

	t.Run("deactivated users are listed", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		gone := d.CreateDeactivatedUser(t, testdb.UserOpts{})
		got, err := svc.ListUsers(ctx, caller(admin), ops.UserSort{})
		wantOK(t, err)
		for _, u := range got {
			if u.ID == gone.ID && u.DeactivatedAt != nil {
				return
			}
		}
		t.Error("the deactivated user is missing")
	})

	t.Run("a database error", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		_, err := svc.ListUsers(cancelled(), caller(admin), ops.UserSort{})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to fetch users")
	})
}

func TestGetUserById(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("returns the user to a site admin", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		target := d.CreateUser(t, testdb.UserOpts{Username: testdb.Ptr("tgt"), PictureURL: testdb.Ptr("https://pics/x")})
		got, err := svc.GetUser(ctx, caller(admin), target.ID)
		wantOK(t, err)
		if got == nil || got.ID != target.ID || got.Name != target.Name || got.Email != target.Email ||
			got.IDPUserID == nil || *got.IDPUserID != target.IDPUserID || got.IsAdmin || got.DeactivatedAt != nil ||
			got.Username == nil || *got.Username != "tgt" || got.PictureURL == nil || *got.PictureURL != "https://pics/x" {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("succeeds with undefined data for an id that does not exist", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		got, err := svc.GetUser(ctx, caller(admin), 2147483000)
		wantOK(t, err)
		if got != nil {
			t.Errorf("got %+v, want nil", got)
		}
	})

	t.Run("refuses a signed-in non-admin, even when asking about themselves", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		_, err := svc.GetUser(ctx, caller(user), user.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, usViewDetails)
	})

	t.Run("refuses a signed-out caller", func(t *testing.T) {
		target := d.CreateUser(t, testdb.UserOpts{})
		_, err := svc.GetUser(ctx, opstest.Anonymous, target.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, usViewDetails)
	})

	t.Run("a database error", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		_, err := svc.GetUser(cancelled(), caller(admin), admin.ID)
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to fetch user details")
	})
}

func TestSetUserActive(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc

	t.Run("lets an admin deactivate a user and then reactivate them", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		target := d.CreateUser(t, testdb.UserOpts{})
		when := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
		env.Clock.Set(when)
		defer env.Clock.Set(time.Now())

		got, err := svc.SetUserActive(ctx, caller(admin), target.ID, ops.UserActiveUpdate{Active: false})
		wantOK(t, err)
		if got == nil || got.ID != target.ID || got.DeactivatedAt == nil || !got.DeactivatedAt.Equal(when) {
			t.Fatalf("deactivated = %+v (deactivated_at from the application clock)", got)
		}
		if r := usRead(t, d, target.ID); r.DeactivatedAt == nil {
			t.Error("the row is still active")
		}

		got, err = svc.SetUserActive(ctx, caller(admin), target.ID, ops.UserActiveUpdate{Active: true})
		wantOK(t, err)
		if got == nil || got.DeactivatedAt != nil {
			t.Fatalf("reactivated = %+v", got)
		}
		if r := usRead(t, d, target.ID); r.DeactivatedAt != nil {
			t.Error("the row is still deactivated")
		}
	})

	t.Run("lets an admin deactivate themselves", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		got, err := svc.SetUserActive(ctx, caller(admin), admin.ID, ops.UserActiveUpdate{Active: false})
		wantOK(t, err)
		if r := usRead(t, d, admin.ID); r.DeactivatedAt == nil {
			t.Error("the admin is still active")
		}
		// Not the old app's answer in production (see SetUserActive): there
		// the read-back re-read the now dead session.
		if got == nil || got.ID != admin.ID {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("refuses a non-admin and leaves the row unchanged", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		target := d.CreateUser(t, testdb.UserOpts{})
		_, err := svc.SetUserActive(ctx, caller(user), target.ID, ops.UserActiveUpdate{Active: false})
		opstest.WantError(t, err, ops.CodeUnauthorized, usModify)
		if r := usRead(t, d, target.ID); r.DeactivatedAt != nil {
			t.Error("the row changed")
		}
	})

	t.Run("refuses a non-admin who targets themselves, and leaves the row unchanged", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		_, err := svc.SetUserActive(ctx, caller(user), user.ID, ops.UserActiveUpdate{Active: false})
		opstest.WantError(t, err, ops.CodeUnauthorized, usModify)
		if r := usRead(t, d, user.ID); r.DeactivatedAt != nil {
			t.Error("the row changed")
		}
	})

	t.Run("refuses a signed-out caller and leaves the row unchanged", func(t *testing.T) {
		target := d.CreateUser(t, testdb.UserOpts{})
		_, err := svc.SetUserActive(ctx, opstest.Anonymous, target.ID, ops.UserActiveUpdate{Active: false})
		opstest.WantError(t, err, ops.CodeUnauthorized, usLoggedIn)
		if r := usRead(t, d, target.ID); r.DeactivatedAt != nil {
			t.Error("the row changed")
		}
	})

	t.Run("SURPRISE: an admin targeting a user id that does not exist gets success with undefined data", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		got, err := svc.SetUserActive(ctx, caller(admin), 2147483000, ops.UserActiveUpdate{Active: false})
		// The type promises a VUser; the update matched no row and the
		// follow-up read found nothing, but the action still reports success.
		wantOK(t, err)
		if got != nil {
			t.Errorf("got %+v, want nil", got)
		}
	})

	t.Run("accepts a suggestion and deactivates and reactivates a user", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		reader := d.CreateUser(t, testdb.UserOpts{})
		s := d.CreateSuggestedProp(t, reader.ID, testdb.SuggestedPropOpts{Text: "A claim."})
		accepted := ops.SuggestionAccepted
		wantOK(t, svc.SetSuggestedPropStatus(ctx, caller(admin), s.ID, ops.SuggestedPropStatusUpdate{Status: &accepted}))
		_, err := svc.SetUserActive(ctx, caller(admin), reader.ID, ops.UserActiveUpdate{Active: false})
		wantOK(t, err)
		_, err = svc.SetUserActive(ctx, caller(admin), reader.ID, ops.UserActiveUpdate{Active: true})
		wantOK(t, err)
	})

	t.Run("a failed update is \"Failed to update user status\"", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		_, err := svc.SetUserActive(cancelled(), caller(admin), admin.ID, ops.UserActiveUpdate{Active: true})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update user status")
	})
}

func TestSetUserIsTest(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	isTest := func(t *testing.T, id int64) bool {
		t.Helper()
		var v bool
		if err := d.Owner.QueryRow(ctx, `SELECT is_test FROM users WHERE id = $1`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}

	t.Run("lets an admin mark a user and then unmark them, and nobody else", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		target, bystander := d.CreateUser(t, testdb.UserOpts{}), d.CreateUser(t, testdb.UserOpts{})
		for _, want := range []bool{true, false} {
			got, err := svc.SetUserIsTest(ctx, caller(admin), target.ID, ops.UserTestUpdate{IsTest: want})
			wantOK(t, err)
			if got == nil || got.ID != target.ID || got.IsTest != want {
				t.Fatalf("got %+v, want is_test %v", got, want)
			}
			if isTest(t, target.ID) != want {
				t.Errorf("the row does not say %v", want)
			}
			if isTest(t, bystander.ID) {
				t.Error("another row changed")
			}
		}
	})

	t.Run("refuses everyone else, themselves included, and leaves the row unchanged", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		_, err := svc.SetUserIsTest(ctx, caller(user), user.ID, ops.UserTestUpdate{IsTest: true})
		opstest.WantError(t, err, ops.CodeUnauthorized, usModify)
		_, err = svc.SetUserIsTest(ctx, opstest.Anonymous, user.ID, ops.UserTestUpdate{IsTest: true})
		opstest.WantError(t, err, ops.CodeUnauthorized, usLoggedIn)
		if isTest(t, user.ID) {
			t.Error("the row changed")
		}
	})

	t.Run("an unknown id is not found", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		_, err := svc.SetUserIsTest(ctx, caller(admin), 2147483000, ops.UserTestUpdate{IsTest: true})
		opstest.WantError(t, err, ops.CodeNotFound, "User not found")
	})

	t.Run("a database error", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		_, err := svc.SetUserIsTest(cancelled(), caller(admin), admin.ID, ops.UserTestUpdate{IsTest: true})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update user status")
	})
}

func TestUpdateUser(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	name := func(v string) ops.UserUpdate { return ops.UserUpdate{Name: ops.Some(v)} }

	// CHANGED ON PURPOSE: the old test let a user change their email too.
	// Email is where notification mail goes and is otherwise set only from
	// the identity provider's verified claims, so it is now refused like any
	// other member a user may not set, and the whole update with it.
	t.Run("refuses a change of email, naming the field, and writes nothing (not the name either)", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		// UserUpdate has no email member (an email in the body is not decoded
		// at all): the raw member names are what carry it to the operation.
		err := svc.UpdateUser(ctx, caller(user), user.ID,
			ops.UserUpdate{Name: ops.Some("Renamed Person")}, []string{"name", "email"})
		opstest.WantError(t, err, ops.CodeValidation, "You cannot update the following fields: email")
		if r := usRead(t, d, user.ID); r.Name != user.Name || r.Email != user.Email || r.IsAdmin {
			t.Errorf("row = %+v", r)
		}
	})

	t.Run("email is named among the other refused members, in the usual order", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		err := svc.UpdateUser(ctx, caller(user), user.ID, ops.UserUpdate{}, []string{"zeta", "email", "name", "7", "Email", "is_admin"})
		opstest.WantError(t, err, ops.CodeValidation, "You cannot update the following fields: 7, zeta, email, Email, is_admin")
	})

	t.Run("lets a user change only their name, leaving the email as it was", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.UpdateUser(ctx, caller(user), user.ID, name("Only Name"), []string{"name"}))
		if r := usRead(t, d, user.ID); r.Name != "Only Name" || r.Email != user.Email {
			t.Errorf("row = %+v", r)
		}
	})

	t.Run("refuses a user who targets another user and leaves that row unchanged", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		victim := d.CreateUser(t, testdb.UserOpts{})
		err := svc.UpdateUser(ctx, caller(user), victim.ID, name("Hijacked"), []string{"name"})
		opstest.WantError(t, err, ops.CodeUnauthorized, usOwnProfile)
		if r := usRead(t, d, victim.ID); r.Name != victim.Name || r.Email != victim.Email {
			t.Errorf("row = %+v", r)
		}
	})

	t.Run("SURPRISE: a site admin cannot update another user's profile either", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		target := d.CreateUser(t, testdb.UserOpts{})
		err := svc.UpdateUser(ctx, caller(admin), target.ID, name("Admin Edit"), []string{"name"})
		opstest.WantError(t, err, ops.CodeUnauthorized, usOwnProfile)
		if r := usRead(t, d, target.ID); r.Name != target.Name {
			t.Errorf("name = %q", r.Name)
		}
	})

	t.Run("refuses a signed-out caller and leaves the row unchanged", func(t *testing.T) {
		target := d.CreateUser(t, testdb.UserOpts{})
		err := svc.UpdateUser(ctx, opstest.Anonymous, target.ID, name("Nobody"), []string{"name"})
		opstest.WantError(t, err, ops.CodeUnauthorized, usOwnProfile)
		if r := usRead(t, d, target.ID); r.Name != target.Name {
			t.Errorf("name = %q", r.Name)
		}
	})

	t.Run("refuses an attempt to make themselves an admin, naming the field, and writes nothing", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		err := svc.UpdateUser(ctx, caller(user), user.ID, ops.UserUpdate{}, []string{"is_admin"})
		opstest.WantError(t, err, ops.CodeValidation, "You cannot update the following fields: is_admin")
		if r := usRead(t, d, user.ID); r.IsAdmin {
			t.Error("the user became an admin")
		}
	})

	t.Run("refuses a mixed update as a whole: allowed fields are not applied when another is forbidden", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		err := svc.UpdateUser(ctx, caller(user), user.ID, name("Half Applied"), []string{"name", "idp_user_id", "is_admin"})
		opstest.WantError(t, err, ops.CodeValidation, "You cannot update the following fields: idp_user_id, is_admin")
		if r := usRead(t, d, user.ID); r.Name != user.Name || r.IDPUserID == nil || *r.IDPUserID != user.IDPUserID || r.IsAdmin {
			t.Errorf("row = %+v", r)
		}
	})

	t.Run("names the refused members in JavaScript's key order: array indices first, ascending", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		err := svc.UpdateUser(ctx, caller(user), user.ID, ops.UserUpdate{},
			[]string{"zeta", "10", "name", "2", "01", "alpha", "4294967295", "4294967294"})
		opstest.WantError(t, err, ops.CodeValidation, "You cannot update the following fields: 2, 10, 4294967294, zeta, 01, alpha, 4294967295")
	})

	// CHANGED ON PURPOSE: this was "A user with this email already exists"
	// (the unique violation). Email is refused before any write now, so that
	// message can no longer happen; the value (another user's address) never
	// reaches the operation, so only the member name is passed here, and
	// internal/api's TestE34UpdateUser sends the address itself.
	t.Run("refuses an email already held by another user as a member it may not set, and writes nothing", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		err := svc.UpdateUser(ctx, caller(user), user.ID, ops.UserUpdate{}, []string{"email"})
		opstest.WantError(t, err, ops.CodeValidation, "You cannot update the following fields: email")
		if r := usRead(t, d, user.ID); r.Email != user.Email {
			t.Errorf("email = %q", r.Email)
		}
	})

	t.Run("SURPRISE: an empty update is not a no-op; it returns a database error", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		err := svc.UpdateUser(ctx, caller(user), user.ID, ops.UserUpdate{}, []string{})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update user")
		if r := usRead(t, d, user.ID); r.Name != user.Name || r.Email != user.Email {
			t.Errorf("row = %+v", r)
		}
	})

	t.Run("no validation: an empty name is stored, a null one is the generic database error", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.UpdateUser(ctx, caller(user), user.ID, name(""), []string{"name"}))
		if r := usRead(t, d, user.ID); r.Name != "" {
			t.Errorf("name = %q", r.Name)
		}
		// CHANGED ON PURPOSE: this sent a null email; email is refused now,
		// so the null that reaches the NOT NULL column is a name.
		err := svc.UpdateUser(ctx, caller(user), user.ID, ops.UserUpdate{Name: ops.Null[string]()}, []string{"name"})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update user")
	})

	t.Run("edits their own name", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		wantOK(t, svc.UpdateUser(ctx, caller(reader), reader.ID, name("A new name"), []string{"name"}))
	})

	t.Run("an impersonating admin edits the target's profile, not their own", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		target := d.CreateUser(t, testdb.UserOpts{})
		imp := &ops.Caller{User: caller(target).User, Impersonator: &caller(admin).User}
		wantOK(t, svc.UpdateUser(ctx, imp, target.ID, name("Set while impersonating"), []string{"name"}))
		err := svc.UpdateUser(ctx, imp, admin.ID, name("Not me"), []string{"name"})
		opstest.WantError(t, err, ops.CodeUnauthorized, usOwnProfile)
		if r := usRead(t, d, target.ID); r.Name != "Set while impersonating" {
			t.Errorf("target name = %q", r.Name)
		}
	})
}
