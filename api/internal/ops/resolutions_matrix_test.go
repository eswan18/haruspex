package ops_test

import (
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The caller matrix of operations.md section 4.2, the rows "resolveProp /
// unresolveProp / deleteResolution": three operations, four kinds of prop,
// the five kinds of caller of matrix_test.go (A anonymous, S signed in and
// in nothing, M forecaster, CA competition admin, SA site admin and not a
// member). Every cell is the exact answer, on a fresh fixture.
//
// The inventory marks M and CA "n/a" for a public competition's prop,
// because a public competition has no members. Here M and CA are members of
// the fixture's PRIVATE competition, which gives them nothing in the public
// one: they answer as S does. "Own personal" has no meaning for an anonymous
// caller; that cell uses somebody's personal prop and gets the sign-in
// refusal like every other anonymous cell.

const (
	rsU14Resolve   = "UNAUTHORIZED: You must be logged in to resolve propositions"
	rsU14Unresolve = "UNAUTHORIZED: You must be logged in to unresolve propositions"
	rsU14Delete    = "UNAUTHORIZED: You must be logged in to delete resolutions"
	rsU15Resolve   = "UNAUTHORIZED: " + rsCannotResolve
	rsU15Unresolve = "UNAUTHORIZED: " + rsCannotUnresolve
	rsNFProp       = "NOT_FOUND: Proposition not found"
	rsNFResolution = "NOT_FOUND: Resolution not found"
)

// rsMatrixProp makes the prop a matrix row is about.
type rsMatrixProp func(t *testing.T, f *matrixFixture) testdb.Prop

func rsOwnPersonal(t *testing.T, f *matrixFixture) testdb.Prop {
	owner := f.self
	if owner.ID == 0 {
		owner = f.target // anonymous owns nothing
	}
	return f.d.CreatePersonalProp(t, owner.ID, testdb.PropOpts{NoCategory: true})
}

func rsOthersPersonal(t *testing.T, f *matrixFixture) testdb.Prop {
	return f.d.CreatePersonalProp(t, f.target.ID, testdb.PropOpts{NoCategory: true})
}

func rsPublicProp(t *testing.T, f *matrixFixture) testdb.Prop {
	return f.d.CreateCompetitionProp(t, f.public.ID, testdb.PropOpts{})
}

func rsPrivateProp(t *testing.T, f *matrixFixture) testdb.Prop {
	return f.d.CreateCompetitionProp(t, f.private.ID, rsDeadlines())
}

// rsMatrixOp runs one of the three operations against the prop and reports
// the cell, having checked that the database agrees with the answer.
type rsMatrixOp func(t *testing.T, f *matrixFixture, prop testdb.Prop) string

func rsMatrixResolve(t *testing.T, f *matrixFixture, prop testdb.Prop) string {
	err := f.svc.ResolveProp(ctx, f.caller, prop.ID, rsYes())
	if written := rsHeader(t, f.d, prop.ID) != nil; written != (err == nil) {
		t.Errorf("answer %q but resolution written = %v", outcome("", err), written)
	}
	return outcome("", err)
}

func rsMatrixUnresolve(t *testing.T, f *matrixFixture, prop testdb.Prop) string {
	f.d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{UserID: &f.owner.ID})
	err := f.svc.UnresolveProp(ctx, f.caller, prop.ID)
	if left := rsHeader(t, f.d, prop.ID) != nil; left != (err != nil) {
		t.Errorf("answer %q but resolution left = %v", outcome("", err), left)
	}
	return outcome("", err)
}

func rsMatrixDelete(t *testing.T, f *matrixFixture, prop testdb.Prop) string {
	resolution := f.d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{UserID: &f.owner.ID})
	err := f.svc.DeleteResolution(ctx, f.caller, resolution.ID)
	if left := rsHeader(t, f.d, prop.ID) != nil; left != (err != nil) {
		t.Errorf("answer %q but resolution left = %v", outcome("", err), left)
	}
	return outcome("", err)
}

func TestCallerMatrixResolutions(t *testing.T) {
	env := opstest.New(t)
	kinds := []string{"A", "S", "M", "CA", "SA"}

	rows := []struct {
		operation string
		prop      rsMatrixProp
		run       rsMatrixOp
		// want is the expected cell per caller kind, in the order of kinds.
		want [5]string
	}{
		{"resolveProp (own personal)", rsOwnPersonal, rsMatrixResolve, [5]string{rsU14Resolve, "ok", "ok", "ok", "ok"}},
		{"unresolveProp (own personal)", rsOwnPersonal, rsMatrixUnresolve, [5]string{rsU14Unresolve, "ok", "ok", "ok", "ok"}},
		{"deleteResolution (own personal)", rsOwnPersonal, rsMatrixDelete, [5]string{rsU14Delete, "ok", "ok", "ok", "ok"}},

		{"resolveProp (public-competition prop)", rsPublicProp, rsMatrixResolve,
			[5]string{rsU14Resolve, rsU15Resolve, rsU15Resolve, rsU15Resolve, "ok"}},
		{"unresolveProp (public-competition prop)", rsPublicProp, rsMatrixUnresolve,
			[5]string{rsU14Unresolve, rsU15Unresolve, rsU15Unresolve, rsU15Unresolve, "ok"}},
		// TRAP: deleteResolution's refusal says "unresolve" too.
		{"deleteResolution (public-competition prop)", rsPublicProp, rsMatrixDelete,
			[5]string{rsU14Delete, rsU15Unresolve, rsU15Unresolve, rsU15Unresolve, "ok"}},

		{"resolveProp (private-competition prop)", rsPrivateProp, rsMatrixResolve,
			[5]string{rsU14Resolve, rsNFProp, rsU15Resolve, "ok", "ok"}},
		{"unresolveProp (private-competition prop)", rsPrivateProp, rsMatrixUnresolve,
			[5]string{rsU14Unresolve, rsNFProp, rsU15Unresolve, "ok", "ok"}},
		{"deleteResolution (private-competition prop)", rsPrivateProp, rsMatrixDelete,
			[5]string{rsU14Delete, rsNFResolution, rsU15Unresolve, "ok", "ok"}},

		// The site admin's "ok" is the web's "rls" view; the member view is
		// the last test below.
		{"resolveProp (other's personal prop)", rsOthersPersonal, rsMatrixResolve,
			[5]string{rsU14Resolve, rsNFProp, rsNFProp, rsNFProp, "ok"}},
		{"unresolveProp (other's personal prop)", rsOthersPersonal, rsMatrixUnresolve,
			[5]string{rsU14Unresolve, rsNFProp, rsNFProp, rsNFProp, "ok"}},
		{"deleteResolution (other's personal prop)", rsOthersPersonal, rsMatrixDelete,
			[5]string{rsU14Delete, rsNFResolution, rsNFResolution, rsNFResolution, "ok"}},
	}

	for _, row := range rows {
		t.Run(row.operation, func(t *testing.T) {
			for i, kind := range kinds {
				t.Run(kind, func(t *testing.T) {
					f := newMatrixFixture(t, env, kind)
					if got := row.run(t, f, row.prop(t, f)); got != row.want[i] {
						t.Errorf("got  %s\nwant %s", got, row.want[i])
					}
				})
			}
		})
	}

	// The same site admin through a bearer token (the member view): another
	// user's personal prop, and a private competition they are not in, do
	// not exist for any of the three: each reads the prop in the caller's
	// view before it writes. CHANGED ON PURPOSE: the four unresolve/delete
	// cells on props outside the view were "ok" (those operations had no
	// view); they now answer as for a prop or resolution that does not exist.
	t.Run("site admin with a bearer token (member view)", func(t *testing.T) {
		cells := []struct {
			name string
			prop rsMatrixProp
			run  rsMatrixOp
			want string
		}{
			{"resolveProp (other's personal prop)", rsOthersPersonal, rsMatrixResolve, rsNFProp},
			{"resolveProp (private-competition prop)", rsPrivateProp, rsMatrixResolve, rsNFProp},
			{"resolveProp (public-competition prop)", rsPublicProp, rsMatrixResolve, "ok"},
			{"resolveProp (own personal)", rsOwnPersonal, rsMatrixResolve, "ok"},
			{"unresolveProp (other's personal prop)", rsOthersPersonal, rsMatrixUnresolve, rsNFProp},
			{"deleteResolution (other's personal prop)", rsOthersPersonal, rsMatrixDelete, rsNFResolution},
			{"unresolveProp (private-competition prop)", rsPrivateProp, rsMatrixUnresolve, rsNFProp},
			{"deleteResolution (private-competition prop)", rsPrivateProp, rsMatrixDelete, rsNFResolution},
			{"unresolveProp (public-competition prop)", rsPublicProp, rsMatrixUnresolve, "ok"},
			{"deleteResolution (public-competition prop)", rsPublicProp, rsMatrixDelete, "ok"},
			{"unresolveProp (own personal)", rsOwnPersonal, rsMatrixUnresolve, "ok"},
			{"deleteResolution (own personal)", rsOwnPersonal, rsMatrixDelete, "ok"},
		}
		for _, c := range cells {
			t.Run(c.name, func(t *testing.T) {
				f := newMatrixFixture(t, env, "SA")
				f.caller = opstest.BearerCaller(f.self, ops.ScopeRead, ops.ScopeWrite)
				if got := c.run(t, f, c.prop(t, f)); got != c.want {
					t.Errorf("got  %s\nwant %s", got, c.want)
				}
			})
		}
	})
}
