package ops_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

func withRole(list []ops.CompetitionWithRole, id int64) *ops.CompetitionWithRole {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

func wantRole(t *testing.T, list []ops.CompetitionWithRole, id int64, role string, canAdd bool) {
	t.Helper()
	c := withRole(list, id)
	if c == nil {
		t.Fatalf("competition %d is not in the list", id)
	}
	got := ""
	if c.Role != nil {
		got = string(*c.Role)
	}
	if got != role || c.CanAddProps != canAdd {
		t.Errorf("competition %d: role %q can_add_props %v, want %q %v", id, got, c.CanAddProps, role, canAdd)
	}
}

func ids[T any](list []T, id func(T) int64) map[int64]bool {
	out := map[int64]bool{}
	for _, v := range list {
		out[id(v)] = true
	}
	return out
}

func withRoleID(c ops.CompetitionWithRole) int64 { return c.ID }
func competitionID(c ops.Competition) int64      { return c.ID }

func TestGetCompetitionById(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	user := d.CreateUser(t, testdb.UserOpts{})
	public := d.CreateCompetition(t, testdb.CompetitionOpts{})
	private := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})

	t.Run("returns a public competition", func(t *testing.T) {
		got, err := svc.GetCompetition(ctx, caller(user), public.ID)
		wantOK(t, err)
		if got.ID != public.ID || got.Name != public.Name || got.IsPrivate ||
			!sameTime(got.ForecastsOpenDate, *public.ForecastsOpenDate) ||
			!sameTime(got.ForecastsCloseDate, *public.ForecastsCloseDate) || !sameTime(got.EndDate, *public.EndDate) {
			t.Errorf("got %+v, want the seeded row %+v", got, public)
		}
		if got.CreatedAt.Location() != time.UTC || got.ForecastsOpenDate.Location() != time.UTC {
			t.Errorf("timestamps are not UTC: %v %v", got.CreatedAt, got.ForecastsOpenDate)
		}
	})

	t.Run("returns a private competition to a member of it", func(t *testing.T) {
		member := d.CreateUser(t, testdb.UserOpts{})
		d.AddMember(t, private.ID, member.ID, testdb.RoleForecaster)
		got, err := svc.GetCompetition(ctx, caller(member), private.ID)
		wantOK(t, err)
		if got.ID != private.ID || !got.IsPrivate || got.ForecastsOpenDate != nil || got.ForecastsCloseDate != nil || got.EndDate != nil {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("returns NOT_FOUND for a private competition to a signed-in non-member", func(t *testing.T) {
		_, err := svc.GetCompetition(ctx, caller(user), private.ID)
		opstest.WantError(t, err, ops.CodeNotFound, "Competition not found")
	})

	t.Run("returns NOT_FOUND for a private competition to a signed-out caller", func(t *testing.T) {
		_, err := svc.GetCompetition(ctx, nil, private.ID)
		opstest.WantError(t, err, ops.CodeNotFound, "Competition not found")
	})

	t.Run("returns a public competition to a signed-out caller", func(t *testing.T) {
		got, err := svc.GetCompetition(ctx, nil, public.ID)
		wantOK(t, err)
		if got.ID != public.ID {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("returns NOT_FOUND for an id that does not exist", func(t *testing.T) {
		_, err := svc.GetCompetition(ctx, caller(user), missingID)
		opstest.WantError(t, err, ops.CodeNotFound, "Competition not found")
	})

	// CHANGED ON PURPOSE: this was "has no view: a bearer site admin still
	// reads a private competition they are not in" and expected the row. A
	// bearer caller now has the member view on every read, so it is
	// NOT_FOUND, as a missing id is; the same admin's session still reads it.
	t.Run("reads in the caller's view: a bearer site admin gets NOT_FOUND for a private competition they are not in", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		_, err := svc.GetCompetition(ctx, opstest.BearerCaller(admin, ops.ScopeRead), private.ID)
		opstest.WantError(t, err, ops.CodeNotFound, "Competition not found")
		got, err := svc.GetCompetition(ctx, caller(admin), private.ID)
		wantOK(t, err)
		if got.ID != private.ID {
			t.Errorf("got %+v", got)
		}
	})
}

func TestGetCompetitions(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	private := func() testdb.Competition { return d.CreatePrivateCompetition(t, testdb.CompetitionOpts{}) }

	t.Run("gives each competition the caller's role and whether they can add props", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		public := d.CreateCompetition(t, testdb.CompetitionOpts{})
		adminOf, forecasterIn := private(), private()
		d.AddMember(t, adminOf.ID, user.ID, testdb.RoleAdmin)
		d.AddMember(t, forecasterIn.ID, user.ID, testdb.RoleForecaster)

		list, err := svc.ListCompetitions(ctx, caller(user))
		wantOK(t, err)
		wantRole(t, list, public.ID, "", false)
		wantRole(t, list, adminOf.ID, "admin", true)
		wantRole(t, list, forecasterIn.ID, "forecaster", false)
	})

	t.Run("lets a site admin add props to public competitions but not to private ones they are not in", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		public := d.CreateCompetition(t, testdb.CompetitionOpts{})
		privateComp := private()

		list, err := svc.ListCompetitions(ctx, caller(admin))
		wantOK(t, err)
		wantRole(t, list, public.ID, "", true)
		wantRole(t, list, privateComp.ID, "", false)
	})

	t.Run("omits a private competition from a non-member's list, and lists it for a member", func(t *testing.T) {
		stranger := d.CreateUser(t, testdb.UserOpts{})
		member := d.CreateUser(t, testdb.UserOpts{})
		privateComp := private()
		d.AddMember(t, privateComp.ID, member.ID, testdb.RoleForecaster)

		asStranger, err := svc.ListCompetitions(ctx, caller(stranger))
		wantOK(t, err)
		asMember, err := svc.ListCompetitions(ctx, caller(member))
		wantOK(t, err)
		if ids(asStranger, withRoleID)[privateComp.ID] {
			t.Error("a non-member was shown the private competition")
		}
		if !ids(asMember, withRoleID)[privateComp.ID] {
			t.Error("a member was not shown their private competition")
		}
	})

	t.Run("omits a private competition from a signed-out caller's list", func(t *testing.T) {
		privateComp := private()
		list, err := svc.ListCompetitions(ctx, nil)
		wantOK(t, err)
		if ids(list, withRoleID)[privateComp.ID] {
			t.Error("a signed-out caller was shown a private competition")
		}
	})

	t.Run("lists competitions to a signed-out caller with no role and no right to add props", func(t *testing.T) {
		public := d.CreateCompetition(t, testdb.CompetitionOpts{})
		list, err := svc.ListCompetitions(ctx, nil)
		wantOK(t, err)
		wantRole(t, list, public.ID, "", false)
	})

	t.Run("orders competitions by name, descending", func(t *testing.T) {
		tag := uniqueName("order")
		user := d.CreateUser(t, testdb.UserOpts{})
		b := d.CreateCompetition(t, testdb.CompetitionOpts{Name: "order_b_" + tag})
		c := d.CreateCompetition(t, testdb.CompetitionOpts{Name: "order_c_" + tag})
		a := d.CreateCompetition(t, testdb.CompetitionOpts{Name: "order_a_" + tag})
		mine := map[int64]bool{a.ID: true, b.ID: true, c.ID: true}

		list, err := svc.ListCompetitions(ctx, caller(user))
		wantOK(t, err)
		var got []int64
		for _, x := range list {
			if mine[x.ID] {
				got = append(got, x.ID)
			}
		}
		if len(got) != 3 || got[0] != c.ID || got[1] != b.ID || got[2] != a.ID {
			t.Errorf("order = %v, want [%d %d %d]", got, c.ID, b.ID, a.ID)
		}
	})

	// tests/integration/core-reads.integration.test.ts, "listCompetitions".
	t.Run("member view omits a private competition a site admin is not in; rls view keeps it", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		comp := private()

		member, err := svc.ListCompetitions(ctx, opstest.BearerCaller(admin, ops.ScopeRead))
		wantOK(t, err)
		rls, err := svc.ListCompetitions(ctx, caller(admin))
		wantOK(t, err)
		if ids(member, withRoleID)[comp.ID] {
			t.Error("the member view showed a site admin a private competition they are not in")
		}
		if !ids(rls, withRoleID)[comp.ID] {
			t.Error("the rls view hid a private competition from a site admin")
		}
	})

	t.Run("reports role and can_add_props for members and admins", func(t *testing.T) {
		forecaster := d.CreateUser(t, testdb.UserOpts{})
		compAdmin := d.CreateUser(t, testdb.UserOpts{})
		comp := private()
		d.AddMember(t, comp.ID, forecaster.ID, testdb.RoleForecaster)
		d.AddMember(t, comp.ID, compAdmin.ID, testdb.RoleAdmin)

		asForecaster, err := svc.ListCompetitions(ctx, opstest.BearerCaller(forecaster, ops.ScopeRead))
		wantOK(t, err)
		asAdmin, err := svc.ListCompetitions(ctx, opstest.BearerCaller(compAdmin, ops.ScopeRead))
		wantOK(t, err)
		wantRole(t, asForecaster, comp.ID, "forecaster", false)
		wantRole(t, asAdmin, comp.ID, "admin", true)
	})

	t.Run("gives only a site admin can_add_props on a public season", func(t *testing.T) {
		reader := d.CreateUser(t, testdb.UserOpts{})
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		comp := d.CreateCompetition(t, testdb.CompetitionOpts{})

		asReader, err := svc.ListCompetitions(ctx, caller(reader))
		wantOK(t, err)
		asAdmin, err := svc.ListCompetitions(ctx, caller(admin))
		wantOK(t, err)
		wantRole(t, asReader, comp.ID, "", false)
		wantRole(t, asAdmin, comp.ID, "", true)
	})

	t.Run("member view for a signed-out caller is the public competitions", func(t *testing.T) {
		public := d.CreateCompetition(t, testdb.CompetitionOpts{})
		privateComp := private()
		list, err := svc.ListCompetitions(ctx, &ops.Caller{View: ops.ViewMember})
		wantOK(t, err)
		got := ids(list, withRoleID)
		if !got[public.ID] || got[privateComp.ID] {
			t.Errorf("public shown %v, private shown %v", got[public.ID], got[privateComp.ID])
		}
	})
}

func TestGetWritableCompetitions(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	private := func() testdb.Competition { return d.CreatePrivateCompetition(t, testdb.CompetitionOpts{}) }

	t.Run("returns private competitions the caller administers and no others, for a non-admin", func(t *testing.T) {
		user := d.CreateUser(t, testdb.UserOpts{})
		public := d.CreateCompetition(t, testdb.CompetitionOpts{})
		adminOf, forecasterIn, notIn := private(), private(), private()
		d.AddMember(t, adminOf.ID, user.ID, testdb.RoleAdmin)
		d.AddMember(t, forecasterIn.ID, user.ID, testdb.RoleForecaster)

		list, err := svc.ListWritableCompetitions(ctx, caller(user))
		wantOK(t, err)
		got := ids(list, competitionID)
		if !got[adminOf.ID] || got[forecasterIn.ID] || got[notIn.ID] || got[public.ID] {
			t.Errorf("writable = %v", got)
		}
	})

	t.Run("returns public competitions to a site admin but not private ones they are not an admin of", func(t *testing.T) {
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		public := d.CreateCompetition(t, testdb.CompetitionOpts{})
		notIn, adminOf := private(), private()
		d.AddMember(t, adminOf.ID, admin.ID, testdb.RoleAdmin)

		list, err := svc.ListWritableCompetitions(ctx, caller(admin))
		wantOK(t, err)
		got := ids(list, competitionID)
		if !got[public.ID] || !got[adminOf.ID] || got[notIn.ID] {
			t.Errorf("writable = %v", got)
		}
	})

	t.Run("refuses a signed-out caller", func(t *testing.T) {
		_, err := svc.ListWritableCompetitions(ctx, nil)
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in")
	})

	t.Run("is an empty list, not null, for someone who can write nowhere", func(t *testing.T) {
		list, err := svc.ListWritableCompetitions(ctx, caller(d.CreateUser(t, testdb.UserOpts{})))
		wantOK(t, err)
		if list == nil || len(list) != 0 {
			t.Errorf("got %#v, want an empty non-nil slice", list)
		}
	})
}

func TestCreateCompetition(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	nulls := func(in ops.CompetitionCreate) ops.CompetitionCreate {
		in.ForecastsOpenDate, in.ForecastsCloseDate, in.EndDate = ops.Null[time.Time](), ops.Null[time.Time](), ops.Null[time.Time]()
		return in
	}
	dates := func(in ops.CompetitionCreate, open, closeDate, end time.Time) ops.CompetitionCreate {
		in.ForecastsOpenDate, in.ForecastsCloseDate, in.EndDate = ops.Some(open), ops.Some(closeDate), ops.Some(end)
		return in
	}
	wantNoRow := func(t *testing.T, name string) {
		t.Helper()
		if competitionByName(t, d, name) != nil {
			t.Errorf("a row named %q was created", name)
		}
	}

	t.Run("lets a site admin create a public competition whose row matches the input, with no members", func(t *testing.T) {
		name := uniqueName("Created public")
		open, closeDate, end := at(day), at(2*day), at(3*day)
		wantOK(t, svc.CreateCompetition(ctx, caller(admin), dates(ops.CompetitionCreate{Name: name}, open, closeDate, end)))

		row := competitionByName(t, d, name)
		if row == nil || row.IsPrivate || !sameTime(row.Open, open) || !sameTime(row.Close, closeDate) || !sameTime(row.End, end) ||
			row.CreatedByUserID == nil || *row.CreatedByUserID != admin.ID {
			t.Fatalf("row = %+v", row)
		}
		if members := membersOf(t, d, row.ID); len(members) != 0 {
			t.Errorf("members = %v, want none", members)
		}
	})

	t.Run("creates a private competition and makes the creator its admin member", func(t *testing.T) {
		name := uniqueName("Created private")
		wantOK(t, svc.CreateCompetition(ctx, caller(admin), nulls(ops.CompetitionCreate{Name: name, IsPrivate: true})))

		row := competitionByName(t, d, name)
		if row == nil || !row.IsPrivate || row.Open != nil || row.Close != nil || row.End != nil ||
			row.CreatedByUserID == nil || *row.CreatedByUserID != admin.ID {
			t.Fatalf("row = %+v", row)
		}
		members := membersOf(t, d, row.ID)
		if len(members) != 1 || members[0] != (memberRow{UserID: admin.ID, Role: "admin"}) {
			t.Errorf("members = %v, want the creator as admin", members)
		}
	})

	// "SURPRISE: created_by_user_id in the input is overwritten with the
	// caller's id" is ported in internal/api, where a request can carry the
	// member; the typed input here has no such field.

	t.Run("refuses a non-admin and creates no row", func(t *testing.T) {
		name := uniqueName("Refused")
		err := svc.CreateCompetition(ctx, caller(d.CreateUser(t, testdb.UserOpts{})), ops.CompetitionCreate{Name: name, IsPrivate: true})
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can create competitions")
		wantNoRow(t, name)
	})

	t.Run("refuses a signed-out caller and creates no row", func(t *testing.T) {
		name := uniqueName("Refused signed out")
		err := svc.CreateCompetition(ctx, nil, ops.CompetitionCreate{Name: name, IsPrivate: true})
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can create competitions")
		wantNoRow(t, name)
	})

	t.Run("refuses a close date before the open date and creates no row", func(t *testing.T) {
		name := uniqueName("Close before open")
		err := svc.CreateCompetition(ctx, caller(admin), dates(ops.CompetitionCreate{Name: name}, at(2*day), at(day), at(3*day)))
		opstest.WantError(t, err, ops.CodeValidation, "Open date must be before close date")
		wantNoRow(t, name)
	})

	t.Run("refuses a close date equal to the open date and creates no row", func(t *testing.T) {
		name := uniqueName("Close equals open")
		same := at(day)
		err := svc.CreateCompetition(ctx, caller(admin), dates(ops.CompetitionCreate{Name: name}, same, same, at(3*day)))
		opstest.WantError(t, err, ops.CodeValidation, "Open date must be before close date")
		wantNoRow(t, name)
	})

	t.Run("refuses an end date not after the close date and creates no row", func(t *testing.T) {
		name := uniqueName("End before close")
		err := svc.CreateCompetition(ctx, caller(admin), dates(ops.CompetitionCreate{Name: name}, at(day), at(3*day), at(2*day)))
		opstest.WantError(t, err, ops.CodeValidation, "Close date must be before end date")
		wantNoRow(t, name)
	})

	t.Run("SURPRISE: a public competition with no dates skips date validation and is refused by the database instead", func(t *testing.T) {
		name := uniqueName("Public no dates")
		err := svc.CreateCompetition(ctx, caller(admin), ops.CompetitionCreate{Name: name})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to create competition")
		wantNoRow(t, name)
	})

	t.Run("SURPRISE: a private competition that omits its dates (rather than passing null) is refused by the database", func(t *testing.T) {
		name := uniqueName("Private omitted dates")
		err := svc.CreateCompetition(ctx, caller(admin), ops.CompetitionCreate{Name: name, IsPrivate: true})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to create competition")
		wantNoRow(t, name)
	})

	t.Run("SURPRISE: a private competition given dates is refused by the database, not by validation, and no member is added", func(t *testing.T) {
		name := uniqueName("Private with dates")
		err := svc.CreateCompetition(ctx, caller(admin), dates(ops.CompetitionCreate{Name: name, IsPrivate: true}, at(day), at(2*day), at(3*day)))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to create competition")
		wantNoRow(t, name)
		var memberships int
		if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM competition_members WHERE user_id = $1 AND competition_id NOT IN (SELECT id FROM competitions)`, admin.ID).Scan(&memberships); err != nil || memberships != 0 {
			t.Errorf("orphan memberships: %d, %v", memberships, err)
		}
	})

	t.Run("a name already taken is refused by the database (the name_unique constraint), with the generic message", func(t *testing.T) {
		taken := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err := svc.CreateCompetition(ctx, caller(admin), dates(ops.CompetitionCreate{Name: taken.Name}, at(day), at(2*day), at(3*day)))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to create competition")
		other := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err = svc.UpdateCompetition(ctx, caller(admin), other.ID, ops.CompetitionUpdate{Name: ops.Some(taken.Name)})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update competition")
	})

	t.Run("a public competition with one date sent as null is refused by the database too", func(t *testing.T) {
		name := uniqueName("Public null end")
		in := dates(ops.CompetitionCreate{Name: name}, at(day), at(2*day), at(3*day))
		in.EndDate = ops.Null[time.Time]()
		err := svc.CreateCompetition(ctx, caller(admin), in)
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to create competition")
		wantNoRow(t, name)
	})

	// tests/integration/user-actions-rls.integration.test.ts, "a site admin".
	t.Run("creates a private and a public competition, and deletes them", func(t *testing.T) {
		privateName, publicName := uniqueName("Private"), uniqueName("Public")
		wantOK(t, svc.CreateCompetition(ctx, caller(admin), nulls(ops.CompetitionCreate{Name: privateName, IsPrivate: true})))
		wantOK(t, svc.CreateCompetition(ctx, caller(admin), dates(ops.CompetitionCreate{Name: publicName}, at(day), at(7*day), at(30*day))))
		for _, name := range []string{privateName, publicName} {
			row := competitionByName(t, d, name)
			if row == nil {
				t.Fatalf("%q was not created", name)
			}
			wantOK(t, svc.DeleteCompetition(ctx, caller(admin), row.ID))
			if competitionByID(t, d, row.ID) != nil {
				t.Errorf("%q was not deleted", name)
			}
		}
	})
}

func TestUpdateCompetition(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})
	rename := func(name string) ops.CompetitionUpdate { return ops.CompetitionUpdate{Name: ops.Some(name)} }
	wantName := func(t *testing.T, id int64, name string) {
		t.Helper()
		if row := competitionByID(t, d, id); row == nil || row.Name != name {
			t.Errorf("row = %+v, want name %q", row, name)
		}
	}

	t.Run("lets a site admin rename a public competition", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		name := uniqueName("Renamed")
		wantOK(t, svc.UpdateCompetition(ctx, caller(admin), competition.ID, rename(name)))
		wantName(t, competition.ID, name)
	})

	t.Run("lets a site admin move the dates of a public competition when the new order is valid", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		end := competition.EndDate.Add(10 * day).UTC().Truncate(time.Microsecond)
		wantOK(t, svc.UpdateCompetition(ctx, caller(admin), competition.ID, ops.CompetitionUpdate{EndDate: ops.Some(end)}))
		if row := competitionByID(t, d, competition.ID); !sameTime(row.End, end) {
			t.Errorf("end_date = %v, want %v", row.End, end)
		}
	})

	t.Run("lets the admin of a private competition rename it", func(t *testing.T) {
		memberAdmin := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, memberAdmin.ID, testdb.RoleAdmin)
		name := uniqueName("Renamed by member admin")
		wantOK(t, svc.UpdateCompetition(ctx, caller(memberAdmin), competition.ID, rename(name)))
		wantName(t, competition.ID, name)
	})

	t.Run("refuses a non-admin with no membership and leaves the row unchanged", func(t *testing.T) {
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		err := svc.UpdateCompetition(ctx, caller(d.CreateUser(t, testdb.UserOpts{})), competition.ID, rename("Nope"))
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can update competitions")
		wantName(t, competition.ID, competition.Name)
	})

	t.Run("refuses a forecaster of a private competition and leaves the row unchanged", func(t *testing.T) {
		forecaster := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, forecaster.ID, testdb.RoleForecaster)
		err := svc.UpdateCompetition(ctx, caller(forecaster), competition.ID, rename("Nope"))
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can update competitions")
		wantName(t, competition.ID, competition.Name)
	})

	t.Run("refuses a non-admin on a public competition and leaves the row unchanged", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err := svc.UpdateCompetition(ctx, caller(d.CreateUser(t, testdb.UserOpts{})), competition.ID, rename("Nope"))
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can update competitions")
		wantName(t, competition.ID, competition.Name)
	})

	t.Run("refuses a signed-out caller and leaves the row unchanged", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err := svc.UpdateCompetition(ctx, nil, competition.ID, rename("Nope"))
		opstest.WantError(t, err, ops.CodeUnauthorized, "You must be logged in")
		wantName(t, competition.ID, competition.Name)
	})

	// "SURPRISE: silently ignores is_private in the input: the rest is
	// applied and the flag stays" is ported in internal/api: is_private is
	// not a member of the typed input, so only a request can send it.

	t.Run("refuses a new close date before the existing open date and leaves the row unchanged", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err := svc.UpdateCompetition(ctx, caller(admin), competition.ID, ops.CompetitionUpdate{
			Name:               ops.Some("Should not apply"),
			ForecastsCloseDate: ops.Some(competition.ForecastsOpenDate.Add(-day)),
		})
		opstest.WantError(t, err, ops.CodeValidation, "Open date must be before close date")
		row := competitionByID(t, d, competition.ID)
		if row.Name != competition.Name || !sameTime(row.Close, *competition.ForecastsCloseDate) {
			t.Errorf("row changed: %+v", row)
		}
	})

	t.Run("refuses a new end date not after the existing close date and leaves the row unchanged", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err := svc.UpdateCompetition(ctx, caller(admin), competition.ID, ops.CompetitionUpdate{EndDate: ops.Some(*competition.ForecastsCloseDate)})
		opstest.WantError(t, err, ops.CodeValidation, "Close date must be before end date")
		if row := competitionByID(t, d, competition.ID); !sameTime(row.End, *competition.EndDate) {
			t.Errorf("end_date changed to %v", row.End)
		}
	})

	// The old "treats an explicit undefined date as 'unchanged' when
	// validating" has no JSON form: undefined is an absent member.
	t.Run("treats an absent date as 'unchanged' when validating", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		name := uniqueName("Undefined date")
		wantOK(t, svc.UpdateCompetition(ctx, caller(admin), competition.ID, rename(name)))
		row := competitionByID(t, d, competition.ID)
		if row.Name != name || !sameTime(row.End, *competition.EndDate) {
			t.Errorf("row = %+v", row)
		}
	})

	t.Run("returns NOT_FOUND to a site admin changing a date of a competition that does not exist", func(t *testing.T) {
		err := svc.UpdateCompetition(ctx, caller(admin), missingID, ops.CompetitionUpdate{EndDate: ops.Some(at(day))})
		opstest.WantError(t, err, ops.CodeNotFound, "Competition not found")
	})

	t.Run("a site admin updating a competition that does not exist (no date fields) is told it was not found", func(t *testing.T) {
		err := svc.UpdateCompetition(ctx, caller(admin), missingID, rename("Ghost"))
		opstest.WantError(t, err, ops.CodeNotFound, "Competition not found")
	})

	t.Run("a non-admin updating a competition that does not exist is refused, not told it was not found", func(t *testing.T) {
		err := svc.UpdateCompetition(ctx, caller(d.CreateUser(t, testdb.UserOpts{})), missingID, rename("Ghost"))
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can update competitions")
	})

	t.Run("SURPRISE: giving a private competition a date passes validation and is refused by the database, leaving the row unchanged", func(t *testing.T) {
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		err := svc.UpdateCompetition(ctx, caller(admin), competition.ID, ops.CompetitionUpdate{EndDate: ops.Some(at(day))})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update competition")
		if row := competitionByID(t, d, competition.ID); row.End != nil {
			t.Errorf("end_date = %v, want null", row.End)
		}
	})

	t.Run("nulling one date of a public competition skips validation and is refused by the database", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err := svc.UpdateCompetition(ctx, caller(admin), competition.ID, ops.CompetitionUpdate{
			Name: ops.Some("Should not apply"), EndDate: ops.Null[time.Time](),
		})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update competition")
		row := competitionByID(t, d, competition.ID)
		if row.Name != competition.Name || !sameTime(row.End, *competition.EndDate) {
			t.Errorf("row changed: %+v", row)
		}
	})

	// operations.md section 6.4 item 53: inferred there, pinned here.
	t.Run("an update with nothing to set is a database error, as the old empty SET was", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err := svc.UpdateCompetition(ctx, caller(admin), competition.ID, ops.CompetitionUpdate{})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update competition")
		err = svc.UpdateCompetition(ctx, caller(d.CreateUser(t, testdb.UserOpts{})), competition.ID, ops.CompetitionUpdate{})
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can update competitions")
	})

	t.Run("a null name reaches the database and is refused there", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err := svc.UpdateCompetition(ctx, caller(admin), competition.ID, ops.CompetitionUpdate{Name: ops.Null[string]()})
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to update competition")
		wantName(t, competition.ID, competition.Name)
	})

	// tests/integration/user-actions-rls.integration.test.ts.
	t.Run("edits the competition", func(t *testing.T) {
		compAdmin := d.CreateUser(t, testdb.UserOpts{})
		comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, comp.ID, compAdmin.ID, testdb.RoleAdmin)
		wantOK(t, svc.UpdateCompetition(ctx, caller(compAdmin), comp.ID, rename(comp.Name+" (renamed)")))
		wantName(t, comp.ID, comp.Name+" (renamed)")
	})

	t.Run("manages a private competition they are not a member of", func(t *testing.T) {
		comp := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		member := d.CreateUser(t, testdb.UserOpts{})
		added, err := svc.AddCompetitionMember(ctx, caller(admin), comp.ID, ops.MemberAdd{UserID: member.ID, Role: ops.RoleForecaster})
		wantOK(t, err)
		if added.UserID != member.ID || added.CompetitionID != comp.ID {
			t.Errorf("added = %+v", added)
		}
		wantOK(t, svc.UpdateCompetition(ctx, caller(admin), comp.ID, rename(comp.Name+" (renamed)")))
		wantName(t, comp.ID, comp.Name+" (renamed)")
	})
}

func TestDeleteCompetition(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	admin := d.CreateAdminUser(t, testdb.UserOpts{})

	t.Run("lets a site admin delete a competition with no props", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		wantOK(t, svc.DeleteCompetition(ctx, caller(admin), competition.ID))
		if competitionByID(t, d, competition.ID) != nil {
			t.Error("the competition is still there")
		}
	})

	t.Run("deletes a private competition together with its memberships", func(t *testing.T) {
		member := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, member.ID, testdb.RoleForecaster)
		wantOK(t, svc.DeleteCompetition(ctx, caller(admin), competition.ID))
		if competitionByID(t, d, competition.ID) != nil || len(membersOf(t, d, competition.ID)) != 0 {
			t.Error("the competition or its memberships are still there")
		}
	})

	t.Run("refuses to delete a competition holding one prop, in the singular, and keeps everything", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		prop := d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		err := svc.DeleteCompetition(ctx, caller(admin), competition.ID)
		opstest.WantError(t, err, ops.CodeValidation, "This competition still has 1 prop. Delete or move them first.")
		var props int
		if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM props WHERE id = $1`, prop.ID).Scan(&props); err != nil || props != 1 {
			t.Errorf("prop rows: %d, %v", props, err)
		}
		if competitionByID(t, d, competition.ID) == nil {
			t.Error("the competition was deleted")
		}
	})

	t.Run("refuses to delete a competition holding several props, in the plural, and keeps everything", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		d.CreateCompetitionProp(t, competition.ID, testdb.PropOpts{})
		err := svc.DeleteCompetition(ctx, caller(admin), competition.ID)
		opstest.WantError(t, err, ops.CodeValidation, "This competition still has 2 props. Delete or move them first.")
		var props int
		if err := d.Owner.QueryRow(ctx, `SELECT count(*) FROM props WHERE competition_id = $1`, competition.ID).Scan(&props); err != nil || props != 2 {
			t.Errorf("prop rows: %d, %v", props, err)
		}
		if competitionByID(t, d, competition.ID) == nil {
			t.Error("the competition was deleted")
		}
	})

	t.Run("refuses a non-admin and keeps the competition", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err := svc.DeleteCompetition(ctx, caller(d.CreateUser(t, testdb.UserOpts{})), competition.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can delete competitions")
		if competitionByID(t, d, competition.ID) == nil {
			t.Error("the competition was deleted")
		}
	})

	t.Run("refuses the admin of a private competition and keeps it and its memberships", func(t *testing.T) {
		memberAdmin := d.CreateUser(t, testdb.UserOpts{})
		competition := d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		d.AddMember(t, competition.ID, memberAdmin.ID, testdb.RoleAdmin)
		err := svc.DeleteCompetition(ctx, caller(memberAdmin), competition.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can delete competitions")
		if competitionByID(t, d, competition.ID) == nil || len(membersOf(t, d, competition.ID)) != 1 {
			t.Error("the competition or its membership went")
		}
	})

	t.Run("refuses a signed-out caller and keeps the competition", func(t *testing.T) {
		competition := d.CreateCompetition(t, testdb.CompetitionOpts{})
		err := svc.DeleteCompetition(ctx, nil, competition.ID)
		opstest.WantError(t, err, ops.CodeUnauthorized, "Only admins can delete competitions")
		if competitionByID(t, d, competition.ID) == nil {
			t.Error("the competition was deleted")
		}
	})

	t.Run("a site admin deleting a competition that does not exist is told it was not found", func(t *testing.T) {
		err := svc.DeleteCompetition(ctx, caller(admin), missingID)
		opstest.WantError(t, err, ops.CodeNotFound, "Competition not found")
	})
}

// The rule (DECISIONS.md 15): a bearer caller has the member view on every
// competition and member read and before every write, even as a site admin,
// and a competition the view hides answers exactly as a missing id does.
//
// The fixture is a site admin who is NOT a member of private competition P
// and IS a member (an admin) of private competition Q.
func TestBearerSiteAdminIsHeldToTheMemberViewOfCompetitions(t *testing.T) {
	env := opstest.New(t)
	d, svc := env.DB, env.Svc
	siteAdmin := d.CreateAdminUser(t, testdb.UserOpts{})
	pOwner := d.CreateUser(t, testdb.UserOpts{})
	pMember := d.CreateUser(t, testdb.UserOpts{})
	qMember := d.CreateUser(t, testdb.UserOpts{})
	inNothing := d.CreateUser(t, testdb.UserOpts{})
	p := privateRunBy(t, d, pOwner)
	d.AddMember(t, p.ID, pMember.ID, testdb.RoleForecaster)
	q := privateRunBy(t, d, siteAdmin)
	d.AddMember(t, q.ID, qMember.ID, testdb.RoleForecaster)
	public := d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(7 * day)})
	// P is not empty: a delete must not reveal that either.
	propInP := d.CreateProp(t, testdb.PropOpts{CompetitionID: &p.ID})
	propInPublic := d.CreateCompetitionProp(t, public.ID, testdb.PropOpts{})

	bearer := opstest.BearerCaller(siteAdmin, ops.ScopeRead, ops.ScopeWrite)
	session := caller(siteAdmin)

	// snapshot is every row a write below could touch, read past row-level
	// security.
	snapshot := func(t *testing.T) string {
		t.Helper()
		var out string
		for _, q := range []string{
			`SELECT coalesce(json_agg(c ORDER BY c.id), '[]')::text FROM (SELECT * FROM competitions) c`,
			`SELECT coalesce(json_agg(m ORDER BY m.id), '[]')::text FROM (SELECT * FROM competition_members) m`,
			`SELECT coalesce(json_agg(x ORDER BY x.id), '[]')::text FROM (SELECT id, text, notes, competition_id, user_id FROM props) x`,
		} {
			var part string
			if err := d.Owner.QueryRow(ctx, q).Scan(&part); err != nil {
				t.Fatal(err)
			}
			out += part + "\n"
		}
		return out
	}
	// same fails unless the two errors are the same refusal (or both nil).
	same := func(t *testing.T, what string, hiddenErr, missingErr error) {
		t.Helper()
		if got, want := outcome("", hiddenErr), outcome("", missingErr); got != want {
			t.Errorf("%s: a hidden competition answers %q, a missing one %q", what, got, want)
		}
	}
	eligibleIDs := func(list []ops.EligibleMember) map[int64]bool {
		ids := map[int64]bool{}
		for _, u := range list {
			ids[u.ID] = true
		}
		return ids
	}

	t.Run("reads with the bearer token return nothing about P, as for a missing id", func(t *testing.T) {
		_, hiddenErr := svc.GetCompetition(ctx, bearer, p.ID)
		_, missingErr := svc.GetCompetition(ctx, bearer, missingID)
		opstest.WantError(t, hiddenErr, ops.CodeNotFound, "Competition not found")
		same(t, "GetCompetition", hiddenErr, missingErr)

		list, err := svc.ListCompetitions(ctx, bearer)
		wantOK(t, err)
		if withRole(list, p.ID) != nil || withRole(list, q.ID) == nil || withRole(list, public.ID) == nil {
			t.Errorf("ListCompetitions = %+v", list)
		}
		writable, err := svc.ListWritableCompetitions(ctx, bearer)
		wantOK(t, err)
		got := map[int64]bool{}
		for _, c := range writable {
			got[c.ID] = true
		}
		if got[p.ID] || !got[q.ID] || !got[public.ID] {
			t.Errorf("ListWritableCompetitions = %v", got)
		}

		roster, err := svc.ListCompetitionMembers(ctx, bearer, p.ID)
		wantOK(t, err)
		missingRoster, err := svc.ListCompetitionMembers(ctx, bearer, missingID)
		wantOK(t, err)
		if roster == nil || len(roster) != 0 || len(missingRoster) != 0 {
			t.Errorf("roster of P = %+v, of a missing id = %+v; want two empty lists", roster, missingRoster)
		}

		role, err := svc.GetCurrentUserRole(ctx, bearer, p.ID)
		wantOK(t, err)
		missingRole, err := svc.GetCurrentUserRole(ctx, bearer, missingID)
		wantOK(t, err)
		if role != nil || missingRole != nil {
			t.Errorf("role in P = %v, in a missing id = %v", role, missingRole)
		}

		count, err := svc.GetMemberCount(ctx, bearer, p.ID)
		wantOK(t, err)
		missingCount, err := svc.GetMemberCount(ctx, bearer, missingID)
		wantOK(t, err)
		if count != 0 || missingCount != 0 {
			t.Errorf("member count of P = %d, of a missing id = %d", count, missingCount)
		}

		// A site admin asking about a competition that is not there gets the
		// whole active directory. P must give the same list, its own members
		// included: leaving them out would name them.
		eligible, err := svc.ListEligibleMembers(ctx, bearer, p.ID)
		wantOK(t, err)
		missingEligible, err := svc.ListEligibleMembers(ctx, bearer, missingID)
		wantOK(t, err)
		if fmt.Sprint(eligible) != fmt.Sprint(missingEligible) {
			t.Errorf("eligible for P = %+v\nfor a missing id = %+v", eligible, missingEligible)
		}
		if ids := eligibleIDs(eligible); !ids[pOwner.ID] || !ids[pMember.ID] || !ids[inNothing.ID] {
			t.Errorf("eligible for P leaves out its members: %v", ids)
		}
	})

	t.Run("writes with the bearer token answer as for a missing competition and change no row", func(t *testing.T) {
		before := snapshot(t)

		// AddCompetitionMember: the foreign key's DATABASE_ERROR, whoever is
		// added; never "already a member"; NOT_FOUND for an unknown user.
		for name, in := range map[string]ops.MemberAdd{
			"a user in nothing":         forecaster(inNothing.ID),
			"someone already in P":      forecaster(pMember.ID),
			"a role outside the enum":   {UserID: inNothing.ID, Role: "owner"},
			"a user who is not there":   forecaster(missingID),
			"the site admin themself":   {UserID: siteAdmin.ID, Role: ops.RoleAdmin},
			"someone in P, as an admin": {UserID: pMember.ID, Role: ops.RoleAdmin},
		} {
			_, hiddenErr := svc.AddCompetitionMember(ctx, bearer, p.ID, in)
			_, missingErr := svc.AddCompetitionMember(ctx, bearer, missingID, in)
			if hiddenErr == nil {
				t.Errorf("AddCompetitionMember (%s) into P succeeded", name)
			}
			same(t, "AddCompetitionMember ("+name+")", hiddenErr, missingErr)
		}
		_, err := svc.AddCompetitionMember(ctx, bearer, p.ID, forecaster(pMember.ID))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to add member")
		_, err = svc.AddCompetitionMember(ctx, bearer, p.ID, forecaster(missingID))
		opstest.WantError(t, err, ops.CodeNotFound, "No active user found with that ID")

		// RemoveCompetitionMember, UpdateMemberRole.
		for name, userID := range map[string]int64{"a member": pMember.ID, "the only admin": pOwner.ID, "nobody": missingID, "self": siteAdmin.ID} {
			hiddenErr := svc.RemoveCompetitionMember(ctx, bearer, p.ID, userID)
			missingErr := svc.RemoveCompetitionMember(ctx, bearer, missingID, userID)
			opstest.WantError(t, hiddenErr, ops.CodeUnauthorized, "Only competition admins can remove members")
			same(t, "RemoveCompetitionMember ("+name+")", hiddenErr, missingErr)
			for _, role := range []ops.CompetitionRole{ops.RoleAdmin, ops.RoleForecaster, "owner"} {
				hiddenErr = svc.UpdateMemberRole(ctx, bearer, p.ID, userID, ops.MemberRoleUpdate{Role: role})
				missingErr = svc.UpdateMemberRole(ctx, bearer, missingID, userID, ops.MemberRoleUpdate{Role: role})
				opstest.WantError(t, hiddenErr, ops.CodeUnauthorized, "Only competition admins can update roles")
				same(t, "UpdateMemberRole ("+name+")", hiddenErr, missingErr)
			}
		}

		// UpdateCompetition: NOT_FOUND where the statement runs, and the
		// same failures an unknown id has where it does not.
		open, closeDate, end := at(day), at(2*day), at(3*day)
		for name, in := range map[string]ops.CompetitionUpdate{
			"a name":             {Name: ops.Some("Renamed through a token")},
			"nothing to set":     {},
			"a null name":        {Name: ops.Null[string]()},
			"dates":              {ForecastsOpenDate: ops.Some(open), ForecastsCloseDate: ops.Some(closeDate), EndDate: ops.Some(end)},
			"dates out of order": {ForecastsOpenDate: ops.Some(end), ForecastsCloseDate: ops.Some(closeDate), EndDate: ops.Some(open)},
			"one date":           {EndDate: ops.Some(end)},
			"a null date":        {EndDate: ops.Null[time.Time]()},
			"a taken name":       {Name: ops.Some(q.Name)},
		} {
			hiddenErr := svc.UpdateCompetition(ctx, bearer, p.ID, in)
			missingErr := svc.UpdateCompetition(ctx, bearer, missingID, in)
			if hiddenErr == nil {
				t.Errorf("UpdateCompetition (%s) on P succeeded", name)
			}
			same(t, "UpdateCompetition ("+name+")", hiddenErr, missingErr)
		}
		opstest.WantError(t, svc.UpdateCompetition(ctx, bearer, p.ID, ops.CompetitionUpdate{Name: ops.Some("Renamed through a token")}),
			ops.CodeNotFound, "Competition not found")

		// DeleteCompetition: NOT_FOUND, not "still has 1 prop".
		hiddenErr := svc.DeleteCompetition(ctx, bearer, p.ID)
		missingErr := svc.DeleteCompetition(ctx, bearer, missingID)
		opstest.WantError(t, hiddenErr, ops.CodeNotFound, "Competition not found")
		same(t, "DeleteCompetition", hiddenErr, missingErr)

		// CreateProp into P: "Competition not found", whatever else is in the
		// body (a missing category would be asked for only once the
		// competition is known to be public).
		for name, in := range map[string]ops.PropCreate{
			"with a category": {Text: prText("Into P"), CategoryID: prCategory(), CompetitionID: &p.ID},
			"without":         {Text: prText("Into P, bare"), CompetitionID: &p.ID},
		} {
			missing := in
			missing.CompetitionID = testdb.Ptr(missingID)
			_, hiddenErr := svc.CreateProp(ctx, bearer, in)
			_, missingErr := svc.CreateProp(ctx, bearer, missing)
			opstest.WantError(t, hiddenErr, ops.CodeNotFound, "Competition not found")
			same(t, "CreateProp ("+name+")", hiddenErr, missingErr)
		}

		// UpdateProp moving a prop the token can edit INTO P: refused as for
		// a destination that does not exist (the foreign key).
		move := func(to int64) (ops.PropUpdate, []string) {
			return ops.PropUpdate{CompetitionID: ops.Some(to)}, []string{"competition_id"}
		}
		toP, members := move(p.ID)
		toMissing, _ := move(missingID)
		hiddenErr = svc.UpdateProp(ctx, bearer, propInPublic.ID, toP, members)
		missingErr = svc.UpdateProp(ctx, bearer, propInPublic.ID, toMissing, members)
		opstest.WantError(t, hiddenErr, ops.CodeDatabase, "Failed to update proposition")
		same(t, "UpdateProp into P", hiddenErr, missingErr)
		// With other members beside it, the whole update is refused.
		withNotes := ops.PropUpdate{CompetitionID: ops.Some(p.ID), Notes: ops.Some("smuggled")}
		opstest.WantError(t, svc.UpdateProp(ctx, bearer, propInPublic.ID, withNotes, []string{"competition_id", "notes"}),
			ops.CodeDatabase, "Failed to update proposition")
		// A prop that is itself hidden (or missing) is the usual silent
		// success, whatever the destination.
		for name, propID := range map[string]int64{"a prop in P": propInP.ID, "a missing prop": missingID} {
			hiddenErr = svc.UpdateProp(ctx, bearer, propID, toP, members)
			missingErr = svc.UpdateProp(ctx, bearer, propID, toMissing, members)
			wantOK(t, hiddenErr)
			same(t, "UpdateProp of "+name+" into P", hiddenErr, missingErr)
		}

		if after := snapshot(t); after != before {
			t.Errorf("a refused bearer write changed the database:\nbefore %s\nafter  %s", before, after)
		}
	})

	t.Run("a member's bearer token still reads and runs their own private competition", func(t *testing.T) {
		asOwner := opstest.BearerCaller(pOwner, ops.ScopeRead, ops.ScopeWrite)
		got, err := svc.GetCompetition(ctx, asOwner, p.ID)
		wantOK(t, err)
		if got.ID != p.ID {
			t.Errorf("got %+v", got)
		}
		roster, err := svc.ListCompetitionMembers(ctx, opstest.BearerCaller(pMember, ops.ScopeRead), p.ID)
		wantOK(t, err)
		if len(roster) != 2 {
			t.Errorf("roster = %+v", roster)
		}
		newcomer := d.CreateUser(t, testdb.UserOpts{})
		_, err = svc.AddCompetitionMember(ctx, asOwner, p.ID, forecaster(newcomer.ID))
		wantOK(t, err)
		wantOK(t, svc.RemoveCompetitionMember(ctx, asOwner, p.ID, newcomer.ID))
	})

	t.Run("the bearer token works as before on Q and on a public competition", func(t *testing.T) {
		// Q: the admin is a member (an admin) of it.
		got, err := svc.GetCompetition(ctx, bearer, q.ID)
		wantOK(t, err)
		if got.ID != q.ID {
			t.Errorf("got %+v", got)
		}
		roster, err := svc.ListCompetitionMembers(ctx, bearer, q.ID)
		wantOK(t, err)
		if len(roster) != 2 || roster[0].UserID != siteAdmin.ID || roster[0].UserEmail == nil || roster[1].UserEmail == nil {
			t.Errorf("roster of Q = %+v", roster)
		}
		role, err := svc.GetCurrentUserRole(ctx, bearer, q.ID)
		wantOK(t, err)
		if role == nil || *role != ops.RoleAdmin {
			t.Errorf("role in Q = %v", role)
		}
		count, err := svc.GetMemberCount(ctx, bearer, q.ID)
		wantOK(t, err)
		if count != 2 {
			t.Errorf("member count of Q = %d", count)
		}
		eligible, err := svc.ListEligibleMembers(ctx, bearer, q.ID)
		wantOK(t, err)
		if ids := eligibleIDs(eligible); ids[siteAdmin.ID] || ids[qMember.ID] || !ids[inNothing.ID] || !ids[pMember.ID] {
			t.Errorf("eligible for Q = %v", ids)
		}
		newcomer := d.CreateUser(t, testdb.UserOpts{})
		added, err := svc.AddCompetitionMember(ctx, bearer, q.ID, forecaster(newcomer.ID))
		wantOK(t, err)
		if added.CompetitionID != q.ID || roleOf(t, d, q.ID, newcomer.ID) != "forecaster" {
			t.Errorf("added = %+v", added)
		}
		_, err = svc.AddCompetitionMember(ctx, bearer, q.ID, forecaster(newcomer.ID))
		opstest.WantError(t, err, ops.CodeValidation, "User is already a member of this competition")
		wantOK(t, svc.UpdateMemberRole(ctx, bearer, q.ID, newcomer.ID, ops.MemberRoleUpdate{Role: ops.RoleAdmin}))
		if roleOf(t, d, q.ID, newcomer.ID) != "admin" {
			t.Error("the role in Q did not change")
		}
		wantOK(t, svc.RemoveCompetitionMember(ctx, bearer, q.ID, newcomer.ID))
		if roleOf(t, d, q.ID, newcomer.ID) != "" {
			t.Error("the member of Q was not removed")
		}
		renamed := uniqueName("Q by token")
		wantOK(t, svc.UpdateCompetition(ctx, bearer, q.ID, ops.CompetitionUpdate{Name: ops.Some(renamed)}))
		if competitionByID(t, d, q.ID).Name != renamed {
			t.Error("Q was not renamed")
		}
		created, err := svc.CreateProp(ctx, bearer, ops.PropCreate{Text: prText("Into Q"), CompetitionID: &q.ID})
		wantOK(t, err)
		if row := prPropByID(t, d, created.PropID); row == nil || row.CompetitionID == nil || *row.CompetitionID != q.ID {
			t.Errorf("created prop = %+v", row)
		}

		// A public competition: site-admin powers stay.
		got, err = svc.GetCompetition(ctx, bearer, public.ID)
		wantOK(t, err)
		if got.ID != public.ID {
			t.Errorf("got %+v", got)
		}
		for name, read := range map[string]func() (int, error){
			"roster": func() (int, error) { l, err := svc.ListCompetitionMembers(ctx, bearer, public.ID); return len(l), err },
			"count":  func() (int, error) { n, err := svc.GetMemberCount(ctx, bearer, public.ID); return int(n), err },
		} {
			if n, err := read(); err != nil || n != 0 {
				t.Errorf("public %s = %d, %v", name, n, err)
			}
		}
		_, err = svc.AddCompetitionMember(ctx, bearer, public.ID, forecaster(inNothing.ID))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to add member") // the trigger, as before
		publicName := uniqueName("Public by token")
		wantOK(t, svc.UpdateCompetition(ctx, bearer, public.ID, ops.CompetitionUpdate{Name: ops.Some(publicName)}))
		if competitionByID(t, d, public.ID).Name != publicName {
			t.Error("the public competition was not renamed")
		}
		// Moving a prop between two competitions the token can see.
		movable := d.CreateCompetitionProp(t, public.ID, testdb.PropOpts{})
		wantOK(t, svc.UpdateProp(ctx, bearer, movable.ID, ops.PropUpdate{CompetitionID: ops.Some(q.ID)}, []string{"competition_id"}))
		if row := prPropByID(t, d, movable.ID); row.CompetitionID == nil || *row.CompetitionID != q.ID {
			t.Errorf("the prop was not moved into Q: %+v", row)
		}
		wantOK(t, svc.UpdateProp(ctx, bearer, movable.ID, ops.PropUpdate{CompetitionID: ops.Null[int64]()}, []string{"competition_id"}))
		if row := prPropByID(t, d, movable.ID); row.CompetitionID != nil {
			t.Errorf("the prop was not moved out of every competition: %+v", row)
		}

		// Deleting: a public competition, and a private one the admin is in.
		emptyPublic := d.CreateCompetition(t, testdb.CompetitionOpts{})
		wantOK(t, svc.DeleteCompetition(ctx, bearer, emptyPublic.ID))
		ownPrivate := privateRunBy(t, d, siteAdmin)
		wantOK(t, svc.DeleteCompetition(ctx, bearer, ownPrivate.ID))
		if competitionByID(t, d, emptyPublic.ID) != nil || competitionByID(t, d, ownPrivate.ID) != nil {
			t.Error("a competition in the member view was not deleted")
		}
		withProp := d.CreateCompetition(t, testdb.CompetitionOpts{})
		d.CreateCompetitionProp(t, withProp.ID, testdb.PropOpts{})
		opstest.WantError(t, svc.DeleteCompetition(ctx, bearer, withProp.ID), ops.CodeValidation,
			"This competition still has 1 prop. Delete or move them first.")
	})

	t.Run("CreateCompetition is not scoped to a competition: a bearer site admin may", func(t *testing.T) {
		privateName, publicName := uniqueName("Token private"), uniqueName("Token public")
		wantOK(t, svc.CreateCompetition(ctx, bearer, ops.CompetitionCreate{
			Name: privateName, IsPrivate: true,
			ForecastsOpenDate: ops.Null[time.Time](), ForecastsCloseDate: ops.Null[time.Time](), EndDate: ops.Null[time.Time](),
		}))
		wantOK(t, svc.CreateCompetition(ctx, bearer, ops.CompetitionCreate{
			Name:              publicName,
			ForecastsOpenDate: ops.Some(at(day)), ForecastsCloseDate: ops.Some(at(2 * day)), EndDate: ops.Some(at(3 * day)),
		}))
		made := competitionByName(t, d, privateName)
		if made == nil || competitionByName(t, d, publicName) == nil {
			t.Fatal("a competition was not created")
		}
		// The creator is its admin member, so it is in their view at once.
		if _, err := svc.GetCompetition(ctx, bearer, made.ID); err != nil {
			t.Errorf("the token cannot read the private competition it created: %v", err)
		}
		// A non-admin's token is refused, as their session is.
		opstest.WantError(t, svc.CreateCompetition(ctx, opstest.BearerCaller(pOwner, ops.ScopeWrite), ops.CompetitionCreate{Name: uniqueName("No")}),
			ops.CodeUnauthorized, "Only admins can create competitions")
	})

	t.Run("the same admin's session is unchanged: P is read and administered", func(t *testing.T) {
		got, err := svc.GetCompetition(ctx, session, p.ID)
		wantOK(t, err)
		if got.ID != p.ID {
			t.Errorf("got %+v", got)
		}
		list, err := svc.ListCompetitions(ctx, session)
		wantOK(t, err)
		if withRole(list, p.ID) == nil {
			t.Error("the session's list has no P")
		}
		roster, err := svc.ListCompetitionMembers(ctx, session, p.ID)
		wantOK(t, err)
		if len(roster) != 2 || roster[0].UserEmail == nil {
			t.Errorf("roster of P = %+v", roster)
		}
		count, err := svc.GetMemberCount(ctx, session, p.ID)
		wantOK(t, err)
		if count != 2 {
			t.Errorf("member count of P = %d", count)
		}
		eligible, err := svc.ListEligibleMembers(ctx, session, p.ID)
		wantOK(t, err)
		if ids := eligibleIDs(eligible); ids[pOwner.ID] || ids[pMember.ID] || !ids[inNothing.ID] {
			t.Errorf("eligible for P = %v", ids)
		}
		_, err = svc.AddCompetitionMember(ctx, session, p.ID, forecaster(pMember.ID))
		opstest.WantError(t, err, ops.CodeValidation, "User is already a member of this competition")
		_, err = svc.AddCompetitionMember(ctx, session, p.ID, forecaster(inNothing.ID))
		wantOK(t, err)
		if roleOf(t, d, p.ID, inNothing.ID) != "forecaster" {
			t.Error("the session did not add a member to P")
		}
		renamed := uniqueName("P by session")
		wantOK(t, svc.UpdateCompetition(ctx, session, p.ID, ops.CompetitionUpdate{Name: ops.Some(renamed)}))
		if competitionByID(t, d, p.ID).Name != renamed {
			t.Error("the session did not rename P")
		}
		// It sees P's prop count, and may move a prop into P.
		opstest.WantError(t, svc.DeleteCompetition(ctx, session, p.ID), ops.CodeValidation,
			"This competition still has 1 prop. Delete or move them first.")
		wantOK(t, svc.UpdateProp(ctx, session, propInPublic.ID, ops.PropUpdate{CompetitionID: ops.Some(p.ID)}, []string{"competition_id"}))
		if row := prPropByID(t, d, propInPublic.ID); row.CompetitionID == nil || *row.CompetitionID != p.ID {
			t.Errorf("the session did not move the prop into P: %+v", row)
		}
	})
}
