package ops_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The caller matrix of operations.md section 4.1: every competition and
// member operation against the five kinds of caller.
//
//	A   anonymous
//	S   signed in, not a member of the competition
//	M   member with role forecaster
//	CA  competition admin (member with role admin, not a site admin)
//	SA  site admin, not a member
//
// A cell is what the operation answers: "ok" (allowed), "ok:<detail>" (allowed,
// and what came back), or "CODE: message" for a refusal, which must match
// exactly. Every cell gets a fresh fixture, so a write in one cannot change
// the answer in another.

const (
	u1 = "UNAUTHORIZED: You must be logged in"
	u2 = "UNAUTHORIZED: Only admins can create competitions"
	u3 = "UNAUTHORIZED: Only admins can update competitions"
	u4 = "UNAUTHORIZED: Only admins can delete competitions"
	u5 = "UNAUTHORIZED: Only competition admins can view eligible members"
	u6 = "UNAUTHORIZED: Only competition admins can add members"
	u7 = "UNAUTHORIZED: Only competition admins can remove members"
	u8 = "UNAUTHORIZED: Only competition admins can update roles"
	nf = "NOT_FOUND: Competition not found"
	na = "n/a" // the cell cannot arise: public competitions have no members
)

type matrixFixture struct {
	d       *testdb.DB
	svc     *ops.Service
	caller  *ops.Caller
	self    testdb.User // the acting user; zero when anonymous
	private testdb.Competition
	public  testdb.Competition
	// other is a forecaster in the private competition who is never the
	// caller; target is an active user who is in nothing.
	other, target testdb.User
	// owner is the private competition's standing admin, so the caller is
	// never its last one.
	owner testdb.User
}

func newMatrixFixture(t *testing.T, env *opstest.Env, kind string) *matrixFixture {
	t.Helper()
	d := env.DB
	f := &matrixFixture{d: d, svc: env.Svc}
	f.private = d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
	f.public = d.CreateCompetition(t, testdb.CompetitionOpts{})
	f.owner = d.CreateUser(t, testdb.UserOpts{})
	f.other = d.CreateUser(t, testdb.UserOpts{})
	f.target = d.CreateUser(t, testdb.UserOpts{})
	d.AddMember(t, f.private.ID, f.owner.ID, testdb.RoleAdmin)
	d.AddMember(t, f.private.ID, f.other.ID, testdb.RoleForecaster)
	switch kind {
	case "A":
		return f
	case "S":
		f.self = d.CreateUser(t, testdb.UserOpts{})
	case "M":
		f.self = d.CreateUser(t, testdb.UserOpts{})
		d.AddMember(t, f.private.ID, f.self.ID, testdb.RoleForecaster)
	case "CA":
		f.self = d.CreateUser(t, testdb.UserOpts{})
		d.AddMember(t, f.private.ID, f.self.ID, testdb.RoleAdmin)
	case "SA":
		f.self = d.CreateAdminUser(t, testdb.UserOpts{})
	default:
		t.Fatalf("unknown caller kind %q", kind)
	}
	f.caller = caller(f.self)
	return f
}

// outcome renders an operation's result as a matrix cell.
func outcome(detail string, err error) string {
	if err == nil {
		if detail == "" {
			return "ok"
		}
		return "ok:" + detail
	}
	var opErr *ops.Error
	if errors.As(err, &opErr) {
		return string(opErr.Code) + ": " + opErr.Message
	}
	return "error: " + err.Error()
}

func TestCallerMatrixCompetitionsAndMembers(t *testing.T) {
	env := opstest.New(t)
	kinds := []string{"A", "S", "M", "CA", "SA"}

	rows := []struct {
		operation string
		run       func(t *testing.T, f *matrixFixture) string
		// want is the expected cell per caller kind, in the order of kinds.
		want [5]string
	}{
		{
			"getCompetitions",
			func(t *testing.T, f *matrixFixture) string {
				list, err := f.svc.ListCompetitions(ctx, f.caller)
				if err != nil {
					return outcome("", err)
				}
				pub, priv := withRole(list, f.public.ID), withRole(list, f.private.ID)
				detail := fmt.Sprintf("public can_add=%v", pub != nil && pub.CanAddProps)
				switch {
				case priv == nil:
					detail += "; private hidden"
				case priv.Role == nil:
					detail += fmt.Sprintf("; private role=null can_add=%v", priv.CanAddProps)
				default:
					detail += fmt.Sprintf("; private role=%s can_add=%v", *priv.Role, priv.CanAddProps)
				}
				return "ok:" + detail
			},
			[5]string{
				"ok:public can_add=false; private hidden",
				"ok:public can_add=false; private hidden",
				"ok:public can_add=false; private role=forecaster can_add=false",
				"ok:public can_add=false; private role=admin can_add=true",
				"ok:public can_add=true; private role=null can_add=false",
			},
		},
		{
			"getCompetitionById (public)",
			func(t *testing.T, f *matrixFixture) string {
				_, err := f.svc.GetCompetition(ctx, f.caller, f.public.ID)
				return outcome("", err)
			},
			[5]string{"ok", "ok", na, na, "ok"},
		},
		{
			"getCompetitionById (private)",
			func(t *testing.T, f *matrixFixture) string {
				_, err := f.svc.GetCompetition(ctx, f.caller, f.private.ID)
				return outcome("", err)
			},
			[5]string{nf, nf, "ok", "ok", "ok"},
		},
		{
			"getWritableCompetitions",
			func(t *testing.T, f *matrixFixture) string {
				list, err := f.svc.ListWritableCompetitions(ctx, f.caller)
				if err != nil {
					return outcome("", err)
				}
				got := ids(list, competitionID)
				return fmt.Sprintf("ok:private=%v public=%v", got[f.private.ID], got[f.public.ID])
			},
			[5]string{u1, "ok:private=false public=false", "ok:private=false public=false", "ok:private=true public=false", "ok:private=false public=true"},
		},
		{
			"createCompetition",
			func(t *testing.T, f *matrixFixture) string {
				return outcome("", f.svc.CreateCompetition(ctx, f.caller, ops.CompetitionCreate{
					Name: uniqueName("Matrix"), IsPrivate: true,
					ForecastsOpenDate: ops.Null[time.Time](), ForecastsCloseDate: ops.Null[time.Time](), EndDate: ops.Null[time.Time](),
				}))
			},
			[5]string{u2, u2, u2, u2, "ok"},
		},
		{
			"updateCompetition (public)",
			func(t *testing.T, f *matrixFixture) string {
				return outcome("", f.svc.UpdateCompetition(ctx, f.caller, f.public.ID, ops.CompetitionUpdate{Name: ops.Some(uniqueName("Renamed"))}))
			},
			[5]string{u1, u3, na, na, "ok"},
		},
		{
			"updateCompetition (private)",
			func(t *testing.T, f *matrixFixture) string {
				return outcome("", f.svc.UpdateCompetition(ctx, f.caller, f.private.ID, ops.CompetitionUpdate{Name: ops.Some(uniqueName("Renamed"))}))
			},
			[5]string{u1, u3, u3, "ok", "ok"},
		},
		{
			"deleteCompetition",
			func(t *testing.T, f *matrixFixture) string {
				return outcome("", f.svc.DeleteCompetition(ctx, f.caller, f.private.ID))
			},
			[5]string{u4, u4, u4, u4, "ok"},
		},
		{
			"deleteCompetition (while it has props)",
			func(t *testing.T, f *matrixFixture) string {
				f.d.CreateCompetitionProp(t, f.private.ID, testdb.PropOpts{})
				return outcome("", f.svc.DeleteCompetition(ctx, f.caller, f.private.ID))
			},
			[5]string{u4, u4, u4, u4, "VALIDATION_ERROR: This competition still has 1 prop. Delete or move them first."},
		},
		{
			"getCompetitionMembers",
			func(t *testing.T, f *matrixFixture) string {
				list, err := f.svc.ListCompetitionMembers(ctx, f.caller, f.private.ID)
				if err != nil {
					return outcome("", err)
				}
				if len(list) == 0 {
					return "ok:empty"
				}
				withEmail := 0
				for _, m := range list {
					if m.UserEmail != nil {
						withEmail++
					}
				}
				switch withEmail {
				case 0:
					return "ok:rows, emails nulled"
				case len(list):
					return "ok:rows, with emails"
				}
				return "ok:rows, SOME emails"
			},
			[5]string{"ok:empty", "ok:empty", "ok:rows, emails nulled", "ok:rows, with emails", "ok:rows, with emails"},
		},
		{
			"getCurrentUserRole",
			func(t *testing.T, f *matrixFixture) string {
				role, err := f.svc.GetCurrentUserRole(ctx, f.caller, f.private.ID)
				if err != nil {
					return outcome("", err)
				}
				if role == nil {
					return "ok:null"
				}
				return "ok:" + string(*role)
			},
			[5]string{"ok:null", "ok:null", "ok:forecaster", "ok:admin", "ok:null"},
		},
		{
			"getMemberCount",
			func(t *testing.T, f *matrixFixture) string {
				n, err := f.svc.GetMemberCount(ctx, f.caller, f.private.ID)
				return outcome(fmt.Sprint(n), err)
			},
			// owner + other, plus the caller when they are a member.
			[5]string{"ok:0", "ok:0", "ok:3", "ok:3", "ok:2"},
		},
		{
			"getEligibleMembers",
			func(t *testing.T, f *matrixFixture) string {
				list, err := f.svc.ListEligibleMembers(ctx, f.caller, f.private.ID)
				if err != nil {
					return outcome("", err)
				}
				got := ids(list, func(u ops.EligibleMember) int64 { return u.ID })
				return fmt.Sprintf("ok:target=%v member=%v", got[f.target.ID], got[f.other.ID])
			},
			[5]string{u1, u5, u5, "ok:target=true member=false", "ok:target=true member=false"},
		},
		{
			"addCompetitionMemberById (private)",
			func(t *testing.T, f *matrixFixture) string {
				_, err := f.svc.AddCompetitionMember(ctx, f.caller, f.private.ID, forecaster(f.target.ID))
				return outcome("", err)
			},
			[5]string{u1, u6, u6, "ok", "ok"},
		},
		{
			"addCompetitionMemberById (public)",
			func(t *testing.T, f *matrixFixture) string {
				_, err := f.svc.AddCompetitionMember(ctx, f.caller, f.public.ID, forecaster(f.target.ID))
				return outcome("", err)
			},
			[5]string{u1, u6, na, na, "DATABASE_ERROR: Failed to add member"},
		},
		{
			"removeCompetitionMember",
			func(t *testing.T, f *matrixFixture) string {
				return outcome("", f.svc.RemoveCompetitionMember(ctx, f.caller, f.private.ID, f.other.ID))
			},
			[5]string{u1, u7, u7, "ok", u7},
		},
		{
			"updateMemberRole",
			func(t *testing.T, f *matrixFixture) string {
				return outcome("", f.svc.UpdateMemberRole(ctx, f.caller, f.private.ID, f.other.ID, ops.MemberRoleUpdate{Role: ops.RoleAdmin}))
			},
			[5]string{u1, u8, u8, "ok", u8},
		},
	}

	for _, row := range rows {
		for i, kind := range kinds {
			want := row.want[i]
			if want == na {
				continue
			}
			t.Run(row.operation+"/"+kind, func(t *testing.T) {
				f := newMatrixFixture(t, env, kind)
				if got := row.run(t, f); got != want {
					t.Errorf("%s as %s\n got: %s\nwant: %s", row.operation, kind, got, want)
				}
			})
		}
	}

	// The two "unless also member-admin" cells, and the two VE cells for the
	// competition admin.
	t.Run("removeCompetitionMember/SA who is also a member-admin", func(t *testing.T) {
		f := newMatrixFixture(t, env, "SA")
		f.d.AddMember(t, f.private.ID, f.self.ID, testdb.RoleAdmin)
		if got := outcome("", f.svc.RemoveCompetitionMember(ctx, f.caller, f.private.ID, f.other.ID)); got != "ok" {
			t.Error(got)
		}
	})
	t.Run("updateMemberRole/SA who is also a member-admin", func(t *testing.T) {
		f := newMatrixFixture(t, env, "SA")
		f.d.AddMember(t, f.private.ID, f.self.ID, testdb.RoleAdmin)
		if got := outcome("", f.svc.UpdateMemberRole(ctx, f.caller, f.private.ID, f.other.ID, ops.MemberRoleUpdate{Role: ops.RoleAdmin})); got != "ok" {
			t.Error(got)
		}
	})
	soleAdmin := func(t *testing.T) (*matrixFixture, testdb.User) {
		t.Helper()
		f := &matrixFixture{d: env.DB, svc: env.Svc}
		f.private = f.d.CreatePrivateCompetition(t, testdb.CompetitionOpts{})
		f.self = f.d.CreateUser(t, testdb.UserOpts{})
		f.d.AddMember(t, f.private.ID, f.self.ID, testdb.RoleAdmin)
		f.caller = caller(f.self)
		return f, f.self
	}
	t.Run("removeCompetitionMember/CA removing self as last admin", func(t *testing.T) {
		f, self := soleAdmin(t)
		got := outcome("", f.svc.RemoveCompetitionMember(ctx, f.caller, f.private.ID, self.ID))
		if got != "VALIDATION_ERROR: Cannot remove the last admin from a competition" {
			t.Error(got)
		}
	})
	t.Run("updateMemberRole/CA demoting the last admin", func(t *testing.T) {
		f, self := soleAdmin(t)
		got := outcome("", f.svc.UpdateMemberRole(ctx, f.caller, f.private.ID, self.ID, ops.MemberRoleUpdate{Role: ops.RoleForecaster}))
		if got != "VALIDATION_ERROR: Cannot demote the last admin" {
			t.Error(got)
		}
	})
}
