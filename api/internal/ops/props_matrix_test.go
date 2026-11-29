package ops_test

import (
	"strings"
	"testing"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// The caller matrix of operations.md section 4.2, the prop and prop-option
// rows (the resolution rows are in the resolutions matrix): every operation
// against the five kinds of caller of matrix_test.go.
//
// Cells are as there, plus "noop": the operation answered success and the
// row was read back unchanged (the silent no-op of an UPDATE or DELETE that
// row-level security matched to nothing).
//
// Where operations.md has "n/a" or a dash for a member of the private
// competition acting on something else (a public season, another user's
// personal prop), the cell here is what really happens: such a caller is an
// ordinary user there.

const (
	prU9   = "UNAUTHORIZED: You must be logged in to create propositions"
	prU10  = "UNAUTHORIZED: Only competition admins can create props"
	prU11  = "UNAUTHORIZED: You cannot create personal propositions"
	prU12  = "UNAUTHORIZED: You must be logged in to update propositions"
	prU13  = "UNAUTHORIZED: You must be logged in to edit propositions"
	prUOut = "UNAUTHORIZED: You've been signed out. Sign in again to send this."
	prNFC  = "NOT_FOUND: Competition not found"
	prNFO  = "NOT_FOUND: Proposition not found or has no options"
	prNFE  = "NOT_FOUND: Proposition not found or you cannot edit it"
)

// prMatrix is the competition fixture of matrix_test.go with props in it.
type prMatrix struct {
	*matrixFixture
	t *testing.T
	// publicProp and privateProp are choice props in the public and the
	// private competition; othersPersonal belongs to f.other.
	publicProp, privateProp, othersPersonal testdb.Prop
	publicOptions, privateOptions           []testdb.PropOption
}

const prOriginalText = "The matrix's original proposition"

func prNewMatrix(t *testing.T, env *opstest.Env, kind string) *prMatrix {
	t.Helper()
	f := newMatrixFixture(t, env, kind)
	d := f.d
	m := &prMatrix{matrixFixture: f, t: t}
	m.publicProp, m.publicOptions = d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"},
		testdb.PropOpts{CompetitionID: &f.public.ID, Text: prOriginalText})
	m.privateProp, m.privateOptions = d.CreateChoiceProp(t, testdb.KindOneOf, []string{"A", "B"},
		testdb.PropOpts{CompetitionID: &f.private.ID, NoCategory: true, Text: prOriginalText})
	m.othersPersonal = d.CreatePersonalProp(t, f.other.ID, testdb.PropOpts{Text: prOriginalText})
	return m
}

// ownPersonal is a personal choice prop of the acting user; ok is false for
// the anonymous caller, who cannot own one.
func (m *prMatrix) ownPersonal() (testdb.Prop, []testdb.PropOption, bool) {
	if m.caller == nil {
		return testdb.Prop{}, nil, false
	}
	p, options := m.d.CreateChoiceProp(m.t, testdb.KindOneOf, []string{"A", "B"},
		testdb.PropOpts{UserID: &m.self.ID, NoCategory: true, Text: prOriginalText})
	return p, options, true
}

// bearer is the acting user through a bearer token (the member view);
// anonymous stays anonymous.
func (m *prMatrix) bearer() *ops.Caller {
	if m.caller == nil {
		return nil
	}
	return prBearer(m.self)
}

func (m *prMatrix) get(who *ops.Caller, propID int64) string {
	got, err := m.svc.GetProp(ctx, who, propID)
	if err != nil {
		return outcome("", err)
	}
	if got == nil {
		return "ok:null"
	}
	return "ok"
}

// list says which of the fixture's three props the caller's list holds.
func (m *prMatrix) list(who *ops.Caller) string {
	list, err := m.svc.ListProps(ctx, who, nil, nil)
	if err != nil {
		return outcome("", err)
	}
	var seen []string
	for _, p := range []struct {
		name string
		id   int64
	}{{"public", m.publicProp.ID}, {"private", m.privateProp.ID}, {"personal", m.othersPersonal.ID}} {
		if prHas(list, p.id) {
			seen = append(seen, p.name)
		}
	}
	return "ok:" + strings.Join(seen, "+")
}

func (m *prMatrix) create(in ops.PropCreate) string {
	in.Text = prText("Matrix")
	created, err := m.svc.CreateProp(ctx, m.caller, in)
	if err != nil {
		if len(prPropsWithText(m.t, m.d, in.Text)) != 0 {
			return "refused but stored: " + outcome("", err)
		}
		return outcome("", err)
	}
	if prPropByID(m.t, m.d, created.PropID) == nil {
		return "ok but not stored"
	}
	return "ok"
}

func (m *prMatrix) update(propID int64) string {
	const edited = "The matrix's edited proposition"
	err := m.svc.UpdateProp(ctx, m.caller, propID, ops.PropUpdate{Text: ops.Some(edited)}, []string{"text"})
	row := prPropByID(m.t, m.d, propID)
	switch {
	case err != nil && row.Text != prOriginalText:
		return "refused but changed: " + outcome("", err)
	case err != nil:
		return outcome("", err)
	case row.Text == edited:
		return "ok"
	}
	return "noop"
}

func (m *prMatrix) delete(propID int64) string {
	err := m.svc.DeleteProp(ctx, m.caller, propID)
	gone := prPropByID(m.t, m.d, propID) == nil
	switch {
	case err != nil && gone:
		return "refused but deleted: " + outcome("", err)
	case err != nil:
		return outcome("", err)
	case gone:
		return "ok"
	}
	return "noop"
}

func (m *prMatrix) rename(propID int64, options []testdb.PropOption) string {
	err := m.svc.UpdatePropOptions(ctx, m.caller, propID, prLabels(options, "A renamed", "B renamed"))
	texts := strings.Join(prOptionTexts(prStoredOptions(m.t, m.d, propID)), ",")
	switch {
	case err != nil && texts != "A,B":
		return "refused but changed: " + outcome("", err)
	case err != nil:
		return outcome("", err)
	case texts == "A renamed,B renamed":
		return "ok"
	}
	return "noop"
}

func TestCallerMatrixProps(t *testing.T) {
	env := opstest.New(t)
	kinds := []string{"A", "S", "M", "CA", "SA"}
	due, resolves := prDeadlines()

	rows := []struct {
		operation string
		run       func(m *prMatrix) string
		// want is the expected cell per caller kind, in the order of kinds.
		want [5]string
	}{
		{
			"getPropById: public-competition prop",
			func(m *prMatrix) string { return m.get(m.caller, m.publicProp.ID) },
			[5]string{"ok", "ok", "ok", "ok", "ok"},
		},
		{
			"getPropById: private-competition prop",
			func(m *prMatrix) string { return m.get(m.caller, m.privateProp.ID) },
			[5]string{"ok:null", "ok:null", "ok", "ok", "ok"},
		},
		{
			"getPropById: someone else's personal prop",
			func(m *prMatrix) string { return m.get(m.caller, m.othersPersonal.ID) },
			[5]string{"ok:null", "ok:null", "ok:null", "ok:null", "ok"},
		},
		{
			"getPropById (member view): private-competition prop",
			func(m *prMatrix) string { return m.get(m.bearer(), m.privateProp.ID) },
			[5]string{"ok:null", "ok:null", "ok", "ok", "ok:null"},
		},
		{
			"getPropById (member view): someone else's personal prop",
			func(m *prMatrix) string { return m.get(m.bearer(), m.othersPersonal.ID) },
			[5]string{"ok:null", "ok:null", "ok:null", "ok:null", "ok:null"},
		},
		{
			"getProps",
			func(m *prMatrix) string { return m.list(m.caller) },
			[5]string{"ok:public", "ok:public", "ok:public+private", "ok:public+private", "ok:public+private+personal"},
		},
		{
			"getProps (member view)",
			func(m *prMatrix) string { return m.list(m.bearer()) },
			[5]string{"ok:public", "ok:public", "ok:public+private", "ok:public+private", "ok:public"},
		},
		{
			"createProp: personal, without the personal-props flag",
			func(m *prMatrix) string { return m.create(ops.PropCreate{Personal: true}) },
			[5]string{prU9, prU11, prU11, prU11, prU11},
		},
		{
			"createProp: personal, with the personal-props flag",
			func(m *prMatrix) string {
				if m.caller != nil {
					prGrantFlag(m.t, m.d, m.self.ID)
				}
				return m.create(ops.PropCreate{Personal: true})
			},
			[5]string{prU9, "ok", "ok", "ok", "ok"},
		},
		{
			"createProp: public competition",
			func(m *prMatrix) string {
				return m.create(ops.PropCreate{CompetitionID: &m.public.ID, CategoryID: prCategory()})
			},
			[5]string{prU9, prU10, prU10, prU10, "ok"},
		},
		{
			"createProp: private competition",
			func(m *prMatrix) string {
				return m.create(ops.PropCreate{CompetitionID: &m.private.ID, ForecastsDueDate: due, ResolutionDueDate: resolves})
			},
			[5]string{prU9, prNFC, prU10, "ok", prU10},
		},
		{
			"updateProp: own personal",
			func(m *prMatrix) string {
				p, _, ok := m.ownPersonal()
				if !ok {
					// Nobody's prop is an anonymous caller's own; the answer
					// does not depend on the prop.
					return m.update(m.othersPersonal.ID)
				}
				return m.update(p.ID)
			},
			[5]string{prU12, "ok", "ok", "ok", "ok"},
		},
		{
			"updateProp: competition prop (private)",
			func(m *prMatrix) string { return m.update(m.privateProp.ID) },
			[5]string{prU12, "noop", "noop", "ok", "ok"},
		},
		{
			"updateProp: competition prop (public)",
			func(m *prMatrix) string { return m.update(m.publicProp.ID) },
			[5]string{prU12, "noop", "noop", "noop", "ok"},
		},
		{
			"updateProp: someone else's personal",
			func(m *prMatrix) string { return m.update(m.othersPersonal.ID) },
			[5]string{prU12, "noop", "noop", "noop", "ok"},
		},
		{
			"deleteProp: own personal",
			func(m *prMatrix) string {
				p, _, ok := m.ownPersonal()
				if !ok {
					return na
				}
				return m.delete(p.ID)
			},
			[5]string{na, "ok", "ok", "ok", "ok"},
		},
		{
			// Deviation: the old function answered an anonymous caller with
			// a success that deleted nothing.
			"deleteProp: competition prop (private)",
			func(m *prMatrix) string { return m.delete(m.privateProp.ID) },
			[5]string{prUOut, "noop", "noop", "ok", "ok"},
		},
		{
			"deleteProp: competition prop (public)",
			func(m *prMatrix) string { return m.delete(m.publicProp.ID) },
			[5]string{prUOut, "noop", "noop", "noop", "ok"},
		},
		{
			"deleteProp: someone else's personal",
			func(m *prMatrix) string { return m.delete(m.othersPersonal.ID) },
			[5]string{prUOut, "noop", "noop", "noop", "ok"},
		},
		{
			"updatePropOptions: competition prop (public)",
			func(m *prMatrix) string { return m.rename(m.publicProp.ID, m.publicOptions) },
			[5]string{prU13, prNFE, prNFE, prNFE, "ok"},
		},
		{
			"updatePropOptions: competition prop (private)",
			func(m *prMatrix) string { return m.rename(m.privateProp.ID, m.privateOptions) },
			[5]string{prU13, prNFO, prNFE, "ok", "ok"},
		},
		{
			"updatePropOptions: own personal",
			func(m *prMatrix) string {
				p, options, ok := m.ownPersonal()
				if !ok {
					return m.rename(m.privateProp.ID, m.privateOptions)
				}
				return m.rename(p.ID, options)
			},
			[5]string{prU13, "ok", "ok", "ok", "ok"},
		},
	}

	for _, row := range rows {
		t.Run(row.operation, func(t *testing.T) {
			for i, kind := range kinds {
				m := prNewMatrix(t, env, kind)
				if got := row.run(m); got != row.want[i] {
					t.Errorf("%-2s: got  %s\n    want %s", kind, got, row.want[i])
				}
			}
		})
	}
}
