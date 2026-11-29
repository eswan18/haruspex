package api_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/eswan18/haruspex/api/internal/testdb"
)

type resolutionRow struct {
	ID         int64
	Resolution *bool
	Voided     bool
	Notes      *string
	UserID     *int64
}

// resolutionOf reads a prop's resolutions row as the owner; nil when there
// is none.
func (h *harness) resolutionOf(t *testing.T, propID int64) *resolutionRow {
	t.Helper()
	var r resolutionRow
	if err := h.DB.Owner.QueryRow(ctx, `SELECT id, resolution, voided, notes, user_id FROM resolutions WHERE prop_id = $1`, propID).
		Scan(&r.ID, &r.Resolution, &r.Voided, &r.Notes, &r.UserID); err != nil {
		return nil
	}
	return &r
}

func (h *harness) outcomes(t *testing.T, propID int64) map[int64]bool {
	t.Helper()
	rows, err := h.DB.Owner.Query(ctx, `SELECT option_id, outcome FROM resolution_options WHERE prop_id = $1`, propID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var option int64
		var outcome bool
		if err := rows.Scan(&option, &outcome); err != nil {
			t.Fatal(err)
		}
		out[option] = outcome
	}
	return out
}

func TestE27ResolveProp(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	admin := session(w.admin)
	resolution := func(propID int64) string { return "/props/" + id(propID) + "/resolution" }
	outcomesBody := func(o []testdb.PropOption, a, b, c bool, rest string) string {
		return fmt.Sprintf(`{"outcomes":[{"option_id":%d,"outcome":%v},{"option_id":%d,"outcome":%v},{"option_id":%d,"outcome":%v}]%s}`,
			o[0].ID, a, o[1].ID, b, o[2].ID, c, rest)
	}

	t.Run("204 for a yes/no prop; the resolver is the caller", func(t *testing.T) {
		prop := w.privateProp(t, h)
		wantNoContent(t, h.do(admin, "PUT", resolution(prop.ID), `{"resolution":true,"notes":"it happened"}`))
		r := h.resolutionOf(t, prop.ID)
		if r == nil || r.Resolution == nil || !*r.Resolution || r.Voided || r.Notes == nil || *r.Notes != "it happened" ||
			r.UserID == nil || *r.UserID != w.admin.ID {
			t.Errorf("row = %+v", r)
		}
	})
	t.Run("204 for a choice prop, with an outcome per option", func(t *testing.T) {
		prop, o := w.privateChoice(t, h, testdb.KindOneOf)
		wantNoContent(t, h.do(admin, "PUT", resolution(prop.ID), outcomesBody(o, false, true, false, "")))
		if r := h.resolutionOf(t, prop.ID); r == nil || r.Resolution != nil || r.Voided || r.Notes != nil {
			t.Errorf("row = %+v", r)
		}
		if got := h.outcomes(t, prop.ID); !reflect.DeepEqual(got, map[int64]bool{o[0].ID: false, o[1].ID: true, o[2].ID: false}) {
			t.Errorf("outcomes = %v", got)
		}
	})
	t.Run("204 for a void, of either kind", func(t *testing.T) {
		prop := w.privateProp(t, h)
		wantNoContent(t, h.do(admin, "PUT", resolution(prop.ID), `{"voided":true}`))
		if r := h.resolutionOf(t, prop.ID); r == nil || !r.Voided || r.Resolution != nil {
			t.Errorf("row = %+v", r)
		}
		choice, o := w.privateChoice(t, h, testdb.KindAnyOf)
		wantNoContent(t, h.do(admin, "PUT", resolution(choice.ID), outcomesBody(o, true, true, false, "")))
		wantNoContent(t, h.do(admin, "PUT", resolution(choice.ID), `{"voided":true,"overwrite":true}`))
		if r := h.resolutionOf(t, choice.ID); !r.Voided || len(h.outcomes(t, choice.ID)) != 0 {
			t.Errorf("row = %+v, outcomes = %v", r, h.outcomes(t, choice.ID))
		}
	})
	t.Run("401 anonymous", func(t *testing.T) {
		prop := w.privateProp(t, h)
		wantError(t, h.do(nil, "PUT", resolution(prop.ID), `{"resolution":true}`), 401, "UNAUTHORIZED", "You must be logged in to resolve propositions")
	})
	t.Run("400 for a voided that is not a JSON boolean, before the prop is looked up", func(t *testing.T) {
		prop := w.privateProp(t, h)
		for _, b := range []string{`{"voided":"yes"}`, `{"voided":null}`, `{"voided":1}`, `{"voided":"true","resolution":true}`} {
			wantError(t, h.do(admin, "PUT", resolution(prop.ID), b), 400, "VALIDATION_ERROR", "voided must be true or false")
		}
		wantError(t, h.do(admin, "PUT", resolution(2147483000), `{"voided":"yes"}`), 400, "VALIDATION_ERROR", "voided must be true or false")
		if h.resolutionOf(t, prop.ID) != nil {
			t.Error("something was written")
		}
	})
	t.Run("404 for an unknown prop and for one the caller cannot see", func(t *testing.T) {
		prop := w.privateProp(t, h)
		wantError(t, h.do(admin, "PUT", resolution(2147483000), `{"resolution":true}`), 404, "NOT_FOUND", "Proposition not found")
		wantError(t, h.do(session(w.outsider), "PUT", resolution(prop.ID), `{"resolution":true}`), 404, "NOT_FOUND", "Proposition not found")
	})
	t.Run("403 for a member who is not an admin", func(t *testing.T) {
		prop := w.privateProp(t, h)
		wantError(t, h.do(session(w.forecaster), "PUT", resolution(prop.ID), `{"resolution":true}`), 403, "UNAUTHORIZED",
			"Only the prop's owner, a competition admin or a site admin can resolve it")
		// A site admin may, member or not.
		wantNoContent(t, h.do(session(w.siteAdmin), "PUT", resolution(prop.ID), `{"resolution":false}`))
	})
	t.Run("400 for each wrong shape", func(t *testing.T) {
		binary := w.privateProp(t, h)
		choice, o := w.privateChoice(t, h, testdb.KindOneOf)
		const void = "A void carries no resolution or outcomes"
		const yesNo = "Yes/no propositions resolve with a single true/false"
		const perOption = "Choice propositions resolve with an outcome per option"
		wantError(t, h.do(admin, "PUT", resolution(binary.ID), `{"voided":true,"resolution":true}`), 400, "VALIDATION_ERROR", void)
		wantError(t, h.do(admin, "PUT", resolution(choice.ID), outcomesBody(o, true, false, false, `,"voided":true`)), 400, "VALIDATION_ERROR", void)
		wantError(t, h.do(admin, "PUT", resolution(binary.ID), `{}`), 400, "VALIDATION_ERROR", yesNo)
		wantError(t, h.do(admin, "PUT", resolution(binary.ID), `{"resolution":null}`), 400, "VALIDATION_ERROR", yesNo)
		wantError(t, h.do(admin, "PUT", resolution(binary.ID), outcomesBody(o, true, false, false, `,"resolution":true`)), 400, "VALIDATION_ERROR", yesNo)
		wantError(t, h.do(admin, "PUT", resolution(choice.ID), `{"resolution":true}`), 400, "VALIDATION_ERROR", perOption)
		wantError(t, h.do(admin, "PUT", resolution(choice.ID), `{}`), 400, "VALIDATION_ERROR", perOption)
	})
	t.Run("an empty outcomes array is supplied; a null one is absent", func(t *testing.T) {
		binary := w.privateProp(t, h)
		choice, o := w.privateChoice(t, h, testdb.KindAnyOf)
		// Supplied: wrong for a yes/no prop even beside a resolution, and
		// wrong beside a void.
		wantError(t, h.do(admin, "PUT", resolution(binary.ID), `{"resolution":true,"outcomes":[]}`), 400, "VALIDATION_ERROR",
			"Yes/no propositions resolve with a single true/false")
		wantError(t, h.do(admin, "PUT", resolution(binary.ID), `{"voided":true,"outcomes":[]}`), 400, "VALIDATION_ERROR",
			"A void carries no resolution or outcomes")
		// Supplied to a choice prop: past the shape check, into the validator.
		wantError(t, h.do(admin, "PUT", resolution(choice.ID), `{"outcomes":[]}`), 400, "VALIDATION_ERROR", fmt.Sprintf(
			"Missing outcome for option %d; Missing outcome for option %d; Missing outcome for option %d", o[0].ID, o[1].ID, o[2].ID))
		// Absent: fine beside a resolution or a void, and missing for a choice prop.
		wantError(t, h.do(admin, "PUT", resolution(choice.ID), `{"outcomes":null}`), 400, "VALIDATION_ERROR",
			"Choice propositions resolve with an outcome per option")
		wantNoContent(t, h.do(admin, "PUT", resolution(binary.ID), `{"resolution":true,"outcomes":null}`))
		wantNoContent(t, h.do(admin, "PUT", resolution(choice.ID), `{"voided":true,"outcomes":null,"resolution":null}`))
	})
	t.Run("400 with the outcome validator's messages joined", func(t *testing.T) {
		choice, o := w.privateChoice(t, h, testdb.KindOneOf)
		wantError(t, h.do(admin, "PUT", resolution(choice.ID), outcomesBody(o, true, true, false, "")), 400, "VALIDATION_ERROR",
			"A pick-one prop must resolve with exactly one option true")
		body := fmt.Sprintf(`{"outcomes":[{"option_id":%d,"outcome":true},{"option_id":%d,"outcome":true},{"option_id":2147483000,"outcome":false}]}`, o[0].ID, o[0].ID)
		wantError(t, h.do(admin, "PUT", resolution(choice.ID), body), 400, "VALIDATION_ERROR", fmt.Sprintf(
			"Option %d appears more than once; Unknown option 2147483000; Missing outcome for option %d; Missing outcome for option %d",
			o[0].ID, o[1].ID, o[2].ID))
		if h.resolutionOf(t, choice.ID) != nil {
			t.Error("something was written")
		}
	})
	t.Run("400 when already resolved or voided, unless overwrite", func(t *testing.T) {
		prop := w.privateProp(t, h)
		wantNoContent(t, h.do(admin, "PUT", resolution(prop.ID), `{"resolution":true}`))
		msg := fmt.Sprintf("Proposition %d already has a resolution", prop.ID)
		wantError(t, h.do(admin, "PUT", resolution(prop.ID), `{"resolution":false}`), 400, "VALIDATION_ERROR", msg)
		wantError(t, h.do(admin, "PUT", resolution(prop.ID), `{"resolution":false,"overwrite":false}`), 400, "VALIDATION_ERROR", msg)
		wantError(t, h.do(admin, "PUT", resolution(prop.ID), `{"voided":true}`), 400, "VALIDATION_ERROR", msg)
		wantNoContent(t, h.do(admin, "PUT", resolution(prop.ID), `{"resolution":false,"overwrite":true}`))
		if r := h.resolutionOf(t, prop.ID); *r.Resolution {
			t.Errorf("row = %+v", r)
		}
		voided := w.privateProp(t, h)
		wantNoContent(t, h.do(admin, "PUT", resolution(voided.ID), `{"voided":true}`))
		wantError(t, h.do(admin, "PUT", resolution(voided.ID), `{"resolution":true}`), 400, "VALIDATION_ERROR",
			fmt.Sprintf("Proposition %d already has a resolution", voided.ID))
	})
	t.Run("overwriting without a switch: absent notes are kept, null clears, the first resolver stays", func(t *testing.T) {
		prop := w.privateProp(t, h)
		wantNoContent(t, h.do(admin, "PUT", resolution(prop.ID), `{"resolution":true,"notes":"first"}`))
		wantNoContent(t, h.do(session(w.siteAdmin), "PUT", resolution(prop.ID), `{"resolution":false,"overwrite":true}`))
		r := h.resolutionOf(t, prop.ID)
		if *r.Resolution || r.Notes == nil || *r.Notes != "first" || *r.UserID != w.admin.ID {
			t.Errorf("after absent notes: %+v", r)
		}
		wantNoContent(t, h.do(session(w.siteAdmin), "PUT", resolution(prop.ID), `{"resolution":false,"overwrite":true,"notes":"second"}`))
		if r := h.resolutionOf(t, prop.ID); r.Notes == nil || *r.Notes != "second" || *r.UserID != w.admin.ID {
			t.Errorf("after a string: %+v", r)
		}
		wantNoContent(t, h.do(session(w.siteAdmin), "PUT", resolution(prop.ID), `{"resolution":true,"overwrite":true,"notes":null}`))
		if r := h.resolutionOf(t, prop.ID); r.Notes != nil || *r.UserID != w.admin.ID {
			t.Errorf("after null: %+v", r)
		}
	})
	t.Run("switching between an answer and a void drops the old notes and names the caller", func(t *testing.T) {
		prop := w.privateProp(t, h)
		wantNoContent(t, h.do(admin, "PUT", resolution(prop.ID), `{"resolution":true,"notes":"an answer's notes"}`))
		wantNoContent(t, h.do(session(w.siteAdmin), "PUT", resolution(prop.ID), `{"voided":true,"overwrite":true}`))
		r := h.resolutionOf(t, prop.ID)
		if !r.Voided || r.Resolution != nil || r.Notes != nil || *r.UserID != w.siteAdmin.ID {
			t.Errorf("after voiding: %+v", r)
		}
		wantNoContent(t, h.do(admin, "PUT", resolution(prop.ID), `{"voided":false,"resolution":false,"overwrite":true,"notes":"back to an answer"}`))
		r = h.resolutionOf(t, prop.ID)
		if r.Voided || r.Resolution == nil || *r.Resolution || *r.Notes != "back to an answer" || *r.UserID != w.admin.ID {
			t.Errorf("after un-voiding: %+v", r)
		}
	})
	t.Run("400 Invalid request body for the other members' wrong types; 400 for a bad path id", func(t *testing.T) {
		prop := w.privateProp(t, h)
		for _, b := range []string{`{"resolution":"true"}`, `{"resolution":true,"overwrite":"yes"}`, `{"resolution":true,"overwrite":null}`,
			`{"resolution":true,"notes":5}`, `{"outcomes":{}}`, `{"outcomes":[{"option_id":1,"outcome":"yes"}]}`} {
			wantError(t, h.do(admin, "PUT", resolution(prop.ID), b), 400, "VALIDATION_ERROR", "Invalid request body")
		}
		wantError(t, h.do(admin, "PUT", "/props/abc/resolution", `{"resolution":true}`), 400, "VALIDATION_ERROR", "Invalid request parameters")
	})
}

func TestE28UnresolveProp(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	prop := w.privateProp(t, h)
	d.CreateResolution(t, prop.ID, true, testdb.ResolutionOpts{})
	path := "/props/" + id(prop.ID) + "/resolution"

	t.Run("401 anonymous", func(t *testing.T) {
		wantError(t, h.do(nil, "DELETE", path, ""), 401, "UNAUTHORIZED", "You must be logged in to unresolve propositions")
	})
	t.Run("404 for an unknown prop and for one the caller cannot see", func(t *testing.T) {
		wantError(t, h.do(session(w.admin), "DELETE", "/props/2147483000/resolution", ""), 404, "NOT_FOUND", "Proposition not found")
		wantError(t, h.do(session(w.outsider), "DELETE", path, ""), 404, "NOT_FOUND", "Proposition not found")
	})
	t.Run("403 for a member who is not an admin", func(t *testing.T) {
		wantError(t, h.do(session(w.forecaster), "DELETE", path, ""), 403, "UNAUTHORIZED",
			"Only the prop's owner, a competition admin or a site admin can unresolve it")
		if h.resolutionOf(t, prop.ID) == nil {
			t.Error("the resolution went anyway")
		}
	})
	t.Run("204, then 404 because there is nothing left to remove", func(t *testing.T) {
		wantNoContent(t, h.do(session(w.admin), "DELETE", path, ""))
		if h.resolutionOf(t, prop.ID) != nil {
			t.Error("the resolution is still there")
		}
		wantError(t, h.do(session(w.admin), "DELETE", path, ""), 404, "NOT_FOUND", fmt.Sprintf("Proposition %d has no resolution", prop.ID))
	})
	t.Run("204 for a void, and a choice prop's outcomes go with the header", func(t *testing.T) {
		voided := w.privateProp(t, h)
		d.CreateVoidResolution(t, voided.ID, testdb.ResolutionOpts{})
		wantNoContent(t, h.do(session(w.admin), "DELETE", "/props/"+id(voided.ID)+"/resolution", ""))
		choice, o := w.privateChoice(t, h, testdb.KindAnyOf)
		d.CreateChoiceResolution(t, choice.ID, []testdb.OptionOutcome{{OptionID: o[0].ID, Outcome: true}}, testdb.ResolutionOpts{})
		wantNoContent(t, h.do(session(w.siteAdmin), "DELETE", "/props/"+id(choice.ID)+"/resolution", ""))
		if h.resolutionOf(t, voided.ID) != nil || h.resolutionOf(t, choice.ID) != nil || len(h.outcomes(t, choice.ID)) != 0 {
			t.Error("something was left behind")
		}
	})
}

func TestE29DeleteResolution(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	prop := w.privateProp(t, h)
	r := h.DB.CreateResolution(t, prop.ID, false, testdb.ResolutionOpts{})
	path := "/resolutions/" + id(r.ID)

	t.Run("401 anonymous", func(t *testing.T) {
		wantError(t, h.do(nil, "DELETE", path, ""), 401, "UNAUTHORIZED", "You must be logged in to delete resolutions")
	})
	t.Run("404 for an unknown resolution and for one the caller cannot see", func(t *testing.T) {
		wantError(t, h.do(session(w.admin), "DELETE", "/resolutions/2147483000", ""), 404, "NOT_FOUND", "Resolution not found")
		wantError(t, h.do(session(w.outsider), "DELETE", path, ""), 404, "NOT_FOUND", "Resolution not found")
	})
	t.Run("403, and the refusal says unresolve", func(t *testing.T) {
		wantError(t, h.do(session(w.forecaster), "DELETE", path, ""), 403, "UNAUTHORIZED",
			"Only the prop's owner, a competition admin or a site admin can unresolve it")
	})
	t.Run("400 for a path id that is not an integer", func(t *testing.T) {
		wantError(t, h.do(session(w.admin), "DELETE", "/resolutions/latest", ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
	})
	t.Run("204, then 404", func(t *testing.T) {
		wantNoContent(t, h.do(session(w.admin), "DELETE", path, ""))
		if h.resolutionOf(t, prop.ID) != nil {
			t.Error("the resolution is still there")
		}
		wantError(t, h.do(session(w.admin), "DELETE", path, ""), 404, "NOT_FOUND", "Resolution not found")
	})
}
