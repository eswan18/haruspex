package api_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/testdb"
)

// vPropMembers is API.md section 3.4 VProp, all twenty members.
var vPropMembers = []string{"prop_id", "prop_text", "prop_notes", "prop_kind", "prop_user_id",
	"prop_forecasts_due_date", "prop_resolution_due_date", "prop_created_by_user_id", "category_id", "category_name",
	"competition_id", "competition_name", "competition_is_private", "competition_forecasts_close_date",
	"competition_forecasts_open_date", "resolution_id", "resolution", "resolution_user_id", "resolution_notes",
	"resolution_voided"}

var optionSummaryMembers = []string{"option_id", "text", "position", "outcome", "user_forecast", "community_average"}

func plus(base []string, more ...string) []string {
	return append(append([]string(nil), base...), more...)
}

// wantFieldsError checks the status and that the body is exactly the
// envelope with code, message and this fields object.
func wantFieldsError(t *testing.T, rec *httptest.ResponseRecorder, status int, message string, fields map[string][]string) {
	t.Helper()
	var got struct {
		Error map[string]json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("status %d, body is not JSON: %q", rec.Code, rec.Body.String())
	}
	var code, msg string
	var gotFields map[string][]string
	_ = json.Unmarshal(got.Error["code"], &code)
	_ = json.Unmarshal(got.Error["message"], &msg)
	_ = json.Unmarshal(got.Error["fields"], &gotFields)
	if rec.Code != status || code != "VALIDATION_ERROR" || msg != message || len(got.Error) != 3 || !reflect.DeepEqual(gotFields, fields) {
		t.Fatalf("got %d %s\nwant %d VALIDATION_ERROR %q fields %v", rec.Code, rec.Body.String(), status, message, fields)
	}
}

// wantNullBody checks a 200 whose whole body is the JSON literal null.
func wantNullBody(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != 200 || rec.Body.String() != "null\n" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %q %q, want 200 null", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

// wantNumber checks a member is a JSON number.
func wantNumber(t *testing.T, obj map[string]any, name string) float64 {
	t.Helper()
	n, ok := obj[name].(float64)
	if !ok {
		t.Fatalf("%s = %#v, want a JSON number", name, obj[name])
	}
	return n
}

// world is the fixture the prop, forecast and resolution tests share: a
// private competition with an admin and a forecaster, a public competition
// still taking forecasts, a site admin in nothing and an outsider.
type world struct {
	private, public             testdb.Competition
	admin, forecaster, outsider testdb.User
	siteAdmin                   testdb.User
	future, later               time.Time
}

func newWorld(t *testing.T, h *harness) world {
	t.Helper()
	d := h.DB
	w := world{
		private:    d.CreatePrivateCompetition(t, testdb.CompetitionOpts{}),
		public:     d.CreateCompetition(t, testdb.CompetitionOpts{ForecastsCloseDate: time.Now().Add(48 * time.Hour)}),
		admin:      d.CreateUser(t, testdb.UserOpts{}),
		forecaster: d.CreateUser(t, testdb.UserOpts{}),
		outsider:   d.CreateUser(t, testdb.UserOpts{}),
		siteAdmin:  d.CreateAdminUser(t, testdb.UserOpts{}),
		future:     time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second),
		later:      time.Now().Add(72 * time.Hour).UTC().Truncate(time.Second),
	}
	d.AddMember(t, w.private.ID, w.admin.ID, testdb.RoleAdmin)
	d.AddMember(t, w.private.ID, w.forecaster.ID, testdb.RoleForecaster)
	return w
}

// privateProp is a binary prop in the private competition, open for a day.
func (w world) privateProp(t *testing.T, h *harness) testdb.Prop {
	t.Helper()
	return h.DB.CreateCompetitionProp(t, w.private.ID, testdb.PropOpts{ForecastsDueDate: &w.future, ResolutionDueDate: &w.later})
}

func (w world) privateChoice(t *testing.T, h *harness, kind string) (testdb.Prop, []testdb.PropOption) {
	t.Helper()
	return h.DB.CreateChoiceProp(t, kind, []string{"Alpha", "Beta", "Gamma"},
		testdb.PropOpts{CompetitionID: &w.private.ID, ForecastsDueDate: &w.future, ResolutionDueDate: &w.later})
}

type propRow struct {
	Text            string
	Kind            string
	Notes           *string
	UserID          *int64
	CompetitionID   *int64
	CreatedByUserID *int64
	ForecastsDue    *time.Time
}

func (h *harness) propRow(t *testing.T, propID int64) *propRow {
	t.Helper()
	var p propRow
	err := h.DB.Owner.QueryRow(ctx,
		`SELECT text, kind, notes, user_id, competition_id, created_by_user_id, forecasts_due_date FROM props WHERE id = $1`, propID).
		Scan(&p.Text, &p.Kind, &p.Notes, &p.UserID, &p.CompetitionID, &p.CreatedByUserID, &p.ForecastsDue)
	if err != nil {
		return nil
	}
	return &p
}

func (h *harness) optionTexts(t *testing.T, propID int64) []string {
	t.Helper()
	rows, err := h.DB.Owner.Query(ctx, `SELECT text FROM prop_options WHERE prop_id = $1 ORDER BY position`, propID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func propIDs(list []map[string]any) []int64 {
	out := make([]int64, 0, len(list))
	for _, o := range list {
		out = append(out, int64(o["prop_id"].(float64)))
	}
	return out
}

func TestE14ListProps(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	binary := w.privateProp(t, h)
	choice, _ := w.privateChoice(t, h, testdb.KindOneOf)
	public := d.CreateCompetitionProp(t, w.public.ID, testdb.PropOpts{})
	standalone := d.CreateProp(t, testdb.PropOpts{})
	personal := d.CreatePersonalProp(t, w.forecaster.ID, testdb.PropOpts{ForecastsDueDate: &w.future})

	t.Run("200 VProp[] by prop_id, every member present, no options attached", func(t *testing.T) {
		list := array(t, h.do(session(w.forecaster), "GET", "/props", ""))
		got := propIDs(list)
		want := []int64{binary.ID, choice.ID, public.ID, standalone.ID, personal.ID}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ids = %v, want %v", got, want)
		}
		for _, p := range list {
			wantMembers(t, p, vPropMembers...)
		}
		b := find(list, "prop_id", binary.ID)
		wantUTC(t, b, "prop_forecasts_due_date")
		wantUTC(t, b, "competition_forecasts_close_date")
		if b["resolution_id"] != nil || b["resolution_voided"] != nil || b["prop_user_id"] != nil || b["competition_is_private"] != true {
			t.Errorf("binary = %v", b)
		}
		if c := find(list, "prop_id", choice.ID); c["prop_kind"] != "one_of" {
			t.Errorf("choice = %v", c)
		}
		if s := find(list, "prop_id", standalone.ID); s["competition_id"] != nil || s["competition_is_private"] != nil || s["competition_name"] != nil {
			t.Errorf("standalone = %v", s)
		}
	})
	t.Run("an empty result is [] and anonymous sees only public and ownerless props", func(t *testing.T) {
		rec := h.do(nil, "GET", "/props?competition_id="+id(w.private.ID), "")
		if rec.Body.String() != "[]\n" {
			t.Errorf("body = %q", rec.Body.String())
		}
		got := propIDs(array(t, h.do(nil, "GET", "/props", "")))
		if !reflect.DeepEqual(got, []int64{public.ID, standalone.ID}) {
			t.Errorf("anonymous ids = %v", got)
		}
	})
	t.Run("competition_id is repeatable and takes the literal null", func(t *testing.T) {
		got := propIDs(array(t, h.do(session(w.forecaster), "GET", "/props?competition_id="+id(w.public.ID)+"&competition_id=null", "")))
		if !reflect.DeepEqual(got, []int64{public.ID, standalone.ID, personal.ID}) {
			t.Errorf("ids = %v", got)
		}
		got = propIDs(array(t, h.do(session(w.forecaster), "GET", "/props?competition_id="+id(w.private.ID)+"&competition_id="+id(w.public.ID), "")))
		if !reflect.DeepEqual(got, []int64{binary.ID, choice.ID, public.ID}) {
			t.Errorf("ids = %v", got)
		}
	})
	t.Run("user_id filters the owner, and the two filters are ANDed", func(t *testing.T) {
		got := propIDs(array(t, h.do(session(w.forecaster), "GET", "/props?user_id="+id(w.forecaster.ID), "")))
		if !reflect.DeepEqual(got, []int64{personal.ID}) {
			t.Errorf("ids = %v", got)
		}
		got = propIDs(array(t, h.do(session(w.forecaster), "GET", "/props?competition_id=null&user_id=null", "")))
		if !reflect.DeepEqual(got, []int64{standalone.ID}) {
			t.Errorf("ids = %v", got)
		}
		got = propIDs(array(t, h.do(session(w.forecaster), "GET", "/props?competition_id="+id(w.private.ID)+"&user_id="+id(w.forecaster.ID), "")))
		if len(got) != 0 {
			t.Errorf("ids = %v, want none", got)
		}
	})
	t.Run("400 for a value that is not an int or null", func(t *testing.T) {
		for _, q := range []string{"competition_id=abc", "competition_id=1.5", "competition_id=", "competition_id=99999999999",
			"user_id=abc", "user_id=NULL", "competition_id=1&competition_id=x"} {
			wantError(t, h.do(session(w.forecaster), "GET", "/props?"+q, ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
		}
	})
}

func TestE15GetProp(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	binary := w.privateProp(t, h)
	choice, options := w.privateChoice(t, h, testdb.KindOneOf)
	d.CreateChoiceForecast(t, w.forecaster.ID, choice.ID, []testdb.OptionProbability{
		{OptionID: options[0].ID, Probability: 0.5}, {OptionID: options[1].ID, Probability: 0.25}, {OptionID: options[2].ID, Probability: 0.25}})

	t.Run("200 PropWithOptions; options [] for a binary prop", func(t *testing.T) {
		rec := h.do(session(w.forecaster), "GET", "/props/"+id(binary.ID), "")
		p := object(t, rec)
		wantMembers(t, p, plus(vPropMembers, "options")...)
		if list, ok := p["options"].([]any); !ok || len(list) != 0 {
			t.Errorf("options = %#v, want []", p["options"])
		}
	})
	t.Run("a choice prop carries its options in position order, with the caller's probability", func(t *testing.T) {
		p := object(t, h.do(session(w.forecaster), "GET", "/props/"+id(choice.ID), ""))
		list := p["options"].([]any)
		if len(list) != 3 {
			t.Fatalf("options = %v", list)
		}
		first := list[0].(map[string]any)
		wantMembers(t, first, optionSummaryMembers...)
		if first["text"] != "Alpha" || first["position"] != float64(0) || first["outcome"] != nil {
			t.Errorf("first = %v", first)
		}
		// The average is held back while the prop is open, even from someone
		// whose own forecast is the only one in it.
		if wantNumber(t, first, "user_forecast") != 0.5 || first["community_average"] != nil {
			t.Errorf("first, while open = %v", first)
		}
		if _, err := d.Owner.Exec(ctx, `UPDATE props SET forecasts_due_date = now() - interval '1 day' WHERE id = $1`, choice.ID); err != nil {
			t.Fatal(err)
		}
		p = object(t, h.do(session(w.forecaster), "GET", "/props/"+id(choice.ID), ""))
		first = p["options"].([]any)[0].(map[string]any)
		if wantNumber(t, first, "user_forecast") != 0.5 || wantNumber(t, first, "community_average") != 0.5 {
			t.Errorf("first, once closed = %v", first)
		}
		// Someone who has not forecast: null, not absent.
		asAdmin := object(t, h.do(session(w.admin), "GET", "/props/"+id(choice.ID), ""))
		o := asAdmin["options"].([]any)[0].(map[string]any)
		wantMembers(t, o, optionSummaryMembers...)
		if o["user_forecast"] != nil || o["community_average"] != 0.5 {
			t.Errorf("as admin = %v", o)
		}
	})
	t.Run("200 with the body null for a missing prop and for one the caller cannot see", func(t *testing.T) {
		wantNullBody(t, h.do(session(w.forecaster), "GET", "/props/2147483000", ""))
		wantNullBody(t, h.do(session(w.outsider), "GET", "/props/"+id(binary.ID), ""))
		wantNullBody(t, h.do(nil, "GET", "/props/"+id(binary.ID), ""))
	})
	t.Run("400 for a path id that is not an integer", func(t *testing.T) {
		wantError(t, h.do(session(w.forecaster), "GET", "/props/abc", ""), 400, "VALIDATION_ERROR", "Invalid request parameters")
	})
}

func TestE16CreateProp(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	d := h.DB
	const fix = "Please fix the validation errors"
	body := func(format string, args ...any) string { return fmt.Sprintf(format, args...) }
	privateBody := body(`{"text":"Will the handler create it?","competition_id":%d,"forecasts_due_date":%q,"resolution_due_date":%q}`,
		w.private.ID, w.future.Format(time.RFC3339), w.later.Format(time.RFC3339))
	// withText is privateBody with another text and extra members appended.
	// (Not a second "text": a member given twice is refused, see
	// TestBodyMemberNamesHaveOneReading.)
	withText := func(b, text, more string) string {
		b = strings.Replace(b, `"text":"Will the handler create it?"`, `"text":`+strconv.Quote(text), 1)
		return b[:len(b)-1] + more + "}"
	}

	t.Run("200 PropCreated", func(t *testing.T) {
		out := object(t, h.do(session(w.admin), "POST", "/props", privateBody))
		wantMembers(t, out, "prop_id")
		row := h.propRow(t, int64(wantNumber(t, out, "prop_id")))
		if row == nil || row.Kind != "binary" || row.CompetitionID == nil || *row.CompetitionID != w.private.ID ||
			row.UserID != nil || row.CreatedByUserID == nil || *row.CreatedByUserID != w.admin.ID || !row.ForecastsDue.Equal(w.future) {
			t.Errorf("row = %+v", row)
		}
	})
	t.Run("a choice prop stores its options trimmed, in order", func(t *testing.T) {
		out := object(t, h.do(session(w.admin), "POST", "/props", body(
			`{"text":"Which one will it be?","kind":"one_of","options":[" Red ","Green"],"competition_id":%d}`, w.private.ID)))
		propID := int64(wantNumber(t, out, "prop_id"))
		if got := h.optionTexts(t, propID); !reflect.DeepEqual(got, []string{"Red", "Green"}) {
			t.Errorf("options = %v", got)
		}
	})
	t.Run("401 anonymous", func(t *testing.T) {
		wantError(t, h.do(nil, "POST", "/props", privateBody), 401, "UNAUTHORIZED", "You must be logged in to create propositions")
	})
	t.Run("400 with every field error at once", func(t *testing.T) {
		past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
		earlier := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
		rec := h.do(session(w.siteAdmin), "POST", "/props", body(
			`{"text":"short","forecasts_due_date":%q,"resolution_due_date":%q,"options":["x"]}`, past, earlier))
		wantFieldsError(t, rec, 400, fix, map[string][]string{
			"text":                {"Proposition text must be at least 8 characters long"},
			"category_id":         {"Category is required"},
			"forecasts_due_date":  {"Forecast deadline must be in the future"},
			"resolution_due_date": {"Resolution deadline must be in the future", "Resolution deadline must be after forecast deadline"},
			"options":             {"Yes/no propositions do not have options"},
		})
	})
	t.Run("a missing text is the text field error, not a malformed body", func(t *testing.T) {
		wantFieldsError(t, h.do(session(w.admin), "POST", "/props", body(`{"competition_id":%d}`, w.private.ID)), 400, fix,
			map[string][]string{"text": {"Proposition text must be at least 8 characters long"}})
	})
	t.Run("an unknown kind is the kind field error and the options are not examined", func(t *testing.T) {
		wantFieldsError(t, h.do(session(w.admin), "POST", "/props",
			body(`{"text":"A long enough text","kind":"weird","options":["x"],"competition_id":%d}`, w.private.ID)), 400, fix,
			map[string][]string{"kind": {"Unknown proposition type"}})
	})
	t.Run("choice option errors, in order", func(t *testing.T) {
		wantFieldsError(t, h.do(session(w.admin), "POST", "/props",
			body(`{"text":"A long enough text","kind":"any_of","options":[" "],"competition_id":%d}`, w.private.ID)), 400, fix,
			map[string][]string{"options": {"At least 2 options are required", "Options cannot be blank"}})
	})
	t.Run("400 Invalid request body: null kind, wrong types, a date without an offset", func(t *testing.T) {
		for _, b := range []string{
			`{"text":"A long enough text","kind":null}`,
			`{"text":12345678}`,
			`{"text":"A long enough text","category_id":"1"}`,
			`{"text":"A long enough text","forecasts_due_date":"2030-01-01T00:00:00"}`,
			`{"text":"A long enough text","forecasts_due_date":"2030-01-01"}`,
			`[]`, `not json`,
		} {
			wantError(t, h.do(session(w.admin), "POST", "/props", b), 400, "VALIDATION_ERROR", "Invalid request body")
		}
	})
	t.Run("a date with an offset is accepted", func(t *testing.T) {
		zone := time.FixedZone("", -5*3600)
		out := object(t, h.do(session(w.admin), "POST", "/props", body(
			`{"text":"Will the offset be honoured?","competition_id":%d,"forecasts_due_date":%q,"resolution_due_date":%q}`,
			w.private.ID, w.future.In(zone).Format(time.RFC3339), w.later.In(zone).Format(time.RFC3339))))
		if row := h.propRow(t, int64(wantNumber(t, out, "prop_id"))); !row.ForecastsDue.Equal(w.future) {
			t.Errorf("stored %v, want %v", row.ForecastsDue, w.future)
		}
	})
	t.Run("403 personal without the flag; 200 with it, owned by the caller", func(t *testing.T) {
		const personal = `{"text":"Will I keep my resolution?","personal":true}`
		wantError(t, h.do(session(w.outsider), "POST", "/props", personal), 403, "UNAUTHORIZED", "You cannot create personal propositions")
		d.SetFeatureFlag(t, "personal-props", &w.outsider.ID, true)
		out := object(t, h.do(session(w.outsider), "POST", "/props", personal))
		row := h.propRow(t, int64(wantNumber(t, out, "prop_id")))
		if row.UserID == nil || *row.UserID != w.outsider.ID || *row.CreatedByUserID != w.outsider.ID || row.CompetitionID != nil {
			t.Errorf("row = %+v", row)
		}
	})
	t.Run("404 for a competition the caller cannot see or that does not exist", func(t *testing.T) {
		wantError(t, h.do(session(w.outsider), "POST", "/props", privateBody), 404, "NOT_FOUND", "Competition not found")
		wantError(t, h.do(session(w.siteAdmin), "POST", "/props", `{"text":"A long enough text","competition_id":2147483000}`),
			404, "NOT_FOUND", "Competition not found")
	})
	t.Run("403 for a forecaster, for a site admin who is not a member-admin, and for a reader in a public season", func(t *testing.T) {
		const msg = "Only competition admins can create props"
		wantError(t, h.do(session(w.forecaster), "POST", "/props", privateBody), 403, "UNAUTHORIZED", msg)
		wantError(t, h.do(session(w.siteAdmin), "POST", "/props", privateBody), 403, "UNAUTHORIZED", msg)
		wantError(t, h.do(session(w.outsider), "POST", "/props",
			body(`{"text":"A long enough text","competition_id":%d,"category_id":%d}`, w.public.ID, testdb.DefaultCategoryID)),
			403, "UNAUTHORIZED", msg)
	})
	t.Run("400 for a public competition's prop with no category", func(t *testing.T) {
		wantFieldsError(t, h.do(session(w.siteAdmin), "POST", "/props",
			body(`{"text":"A long enough text","competition_id":%d}`, w.public.ID)), 400, fix,
			map[string][]string{"category_id": {"Category is required for public competition props"}})
		object(t, h.do(session(w.siteAdmin), "POST", "/props",
			body(`{"text":"A public season prop","competition_id":%d,"category_id":%d}`, w.public.ID, testdb.DefaultCategoryID)))
	})
	t.Run("500 for what only the database refuses", func(t *testing.T) {
		// Neither personal nor in a competition: left to row-level security.
		wantError(t, h.do(session(w.outsider), "POST", "/props",
			body(`{"text":"A long enough text","category_id":%d}`, testdb.DefaultCategoryID)),
			500, "DATABASE_ERROR", "Failed to create proposition")
	})
	t.Run("owner fields in the body are ignored: the author is the caller and the prop is nobody's", func(t *testing.T) {
		out := object(t, h.do(session(w.admin), "POST", "/props", body(
			`{"text":"Whose prop is this anyway?","competition_id":%d,"user_id":%d,"created_by_user_id":%d}`,
			w.private.ID, w.outsider.ID, w.outsider.ID)))
		row := h.propRow(t, int64(wantNumber(t, out, "prop_id")))
		if row.UserID != nil || row.CreatedByUserID == nil || *row.CreatedByUserID != w.admin.ID {
			t.Errorf("row = %+v", row)
		}
	})
	t.Run("notify_members tells the notifier after the commit; without it nobody is told", func(t *testing.T) {
		h.Svc.Wait()
		before := len(h.Notifier.PropAddedCalls())
		object(t, h.do(session(w.admin), "POST", "/props", withText(privateBody, "Quiet one, no mail please", "")))
		h.Svc.Wait()
		if n := len(h.Notifier.PropAddedCalls()); n != before {
			t.Fatalf("notified %d times without notify_members", n-before)
		}
		out := object(t, h.do(session(w.admin), "POST", "/props", withText(privateBody, "Loud one, tell everyone", `,"notify_members":true`)))
		h.Svc.Wait()
		calls := h.Notifier.PropAddedCalls()
		if len(calls) != before+1 {
			t.Fatalf("notified %d times, want 1", len(calls)-before)
		}
		c := calls[len(calls)-1]
		if c.AuthorID != w.admin.ID || c.CompetitionID != w.private.ID || c.CompetitionName != w.private.Name ||
			c.PropID != int64(wantNumber(t, out, "prop_id")) || c.PropText != "Loud one, tell everyone" ||
			c.ForecastsDueDate == nil || !c.ForecastsDueDate.Equal(w.future) {
			t.Errorf("notice = %+v", c)
		}
	})
	t.Run("a public competition announces nothing even when asked", func(t *testing.T) {
		h.Svc.Wait()
		before := len(h.Notifier.PropAddedCalls())
		object(t, h.do(session(w.siteAdmin), "POST", "/props", body(
			`{"text":"A public prop, announced?","competition_id":%d,"category_id":%d,"notify_members":true}`, w.public.ID, testdb.DefaultCategoryID)))
		h.Svc.Wait()
		if n := len(h.Notifier.PropAddedCalls()); n != before {
			t.Errorf("notified %d times", n-before)
		}
	})
	t.Run("a notifier that panics does not fail the create", func(t *testing.T) {
		h.Notifier.Panic = true
		defer func() { h.Svc.Wait(); h.Notifier.Panic = false }()
		out := object(t, h.do(session(w.admin), "POST", "/props", withText(privateBody, "The mail blows up here", `,"notify_members":true`)))
		if h.propRow(t, int64(wantNumber(t, out, "prop_id"))) == nil {
			t.Error("the prop was not written")
		}
	})
}

func TestE17UpdateProp(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	prop := h.DB.CreateCompetitionProp(t, w.private.ID, testdb.PropOpts{Notes: testdb.Ptr("original notes"), ForecastsDueDate: &w.future})
	path := "/props/" + id(prop.ID)

	t.Run("204, and absent members are left alone", func(t *testing.T) {
		wantNoContent(t, h.do(session(w.admin), "PATCH", path, `{"text":"A new and longer text"}`))
		row := h.propRow(t, prop.ID)
		if row.Text != "A new and longer text" || row.Notes == nil || *row.Notes != "original notes" || !row.ForecastsDue.Equal(w.future) {
			t.Errorf("row = %+v", row)
		}
	})
	t.Run("null sets the column to NULL", func(t *testing.T) {
		wantNoContent(t, h.do(session(w.admin), "PATCH", path, `{"notes":null,"forecasts_due_date":null}`))
		if row := h.propRow(t, prop.ID); row.Notes != nil || row.ForecastsDue != nil || row.Text != "A new and longer text" {
			t.Errorf("row = %+v", row)
		}
	})
	t.Run("401 anonymous", func(t *testing.T) {
		wantError(t, h.do(nil, "PATCH", path, `{"text":"A new and longer text"}`), 401, "UNAUTHORIZED", "You must be logged in to update propositions")
	})
	t.Run("400 for a body with a kind member, whatever its value", func(t *testing.T) {
		for _, b := range []string{`{"kind":"one_of"}`, `{"kind":"binary","text":"A new and longer text"}`, `{"kind":null}`, `{"kind":7}`} {
			wantError(t, h.do(session(w.admin), "PATCH", path, b), 400, "VALIDATION_ERROR", "The kind of a proposition cannot be changed")
		}
	})
	t.Run("400 with fields for a short text; an empty string is not caught", func(t *testing.T) {
		wantFieldsError(t, h.do(session(w.admin), "PATCH", path, `{"text":"  short  "}`), 400,
			"Proposition text must be at least 8 characters long", map[string][]string{"text": {"Text is too short"}})
		wantNoContent(t, h.do(session(w.admin), "PATCH", path, `{"text":""}`))
		if row := h.propRow(t, prop.ID); row.Text != "" {
			t.Errorf("text = %q", row.Text)
		}
	})
	t.Run("500 for a body with no recognised member, and for a null text", func(t *testing.T) {
		wantError(t, h.do(session(w.admin), "PATCH", path, `{}`), 500, "DATABASE_ERROR", "Failed to update proposition")
		wantError(t, h.do(session(w.admin), "PATCH", path, `{"text":null}`), 500, "DATABASE_ERROR", "Failed to update proposition")
	})
	t.Run("owner fields are ignored; a body with only those is the empty update", func(t *testing.T) {
		wantNoContent(t, h.do(session(w.admin), "PATCH", path,
			`{"notes":"kept","user_id":`+id(w.outsider.ID)+`,"created_by_user_id":`+id(w.outsider.ID)+`}`))
		if row := h.propRow(t, prop.ID); row.UserID != nil || row.CreatedByUserID != nil || row.Notes == nil || *row.Notes != "kept" {
			t.Errorf("row = %+v", row)
		}
		wantError(t, h.do(session(w.admin), "PATCH", path, `{"user_id":`+id(w.outsider.ID)+`}`), 500, "DATABASE_ERROR", "Failed to update proposition")
	})
	t.Run("204 and nothing changes for an unknown id and for a caller who may not edit", func(t *testing.T) {
		wantNoContent(t, h.do(session(w.admin), "PATCH", "/props/2147483000", `{"notes":"x"}`))
		wantNoContent(t, h.do(session(w.forecaster), "PATCH", path, `{"notes":"hijacked"}`))
		wantNoContent(t, h.do(session(w.outsider), "PATCH", path, `{"notes":"hijacked"}`))
		if row := h.propRow(t, prop.ID); *row.Notes != "kept" {
			t.Errorf("notes = %q", *row.Notes)
		}
	})
	t.Run("400 for a malformed body or path", func(t *testing.T) {
		wantError(t, h.do(session(w.admin), "PATCH", path, `{"text":5}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(w.admin), "PATCH", "/props/x", `{"notes":"x"}`), 400, "VALIDATION_ERROR", "Invalid request parameters")
	})
}

func TestE18DeleteProp(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	prop := w.privateProp(t, h)
	path := "/props/" + id(prop.ID)

	t.Run("401 anonymous, with the signed-out text", func(t *testing.T) {
		wantError(t, h.do(nil, "DELETE", path, ""), 401, "UNAUTHORIZED", "You've been signed out. Sign in again to send this.")
	})
	t.Run("204 and nothing is deleted for a caller who may not, and for an unknown id", func(t *testing.T) {
		wantNoContent(t, h.do(session(w.forecaster), "DELETE", path, ""))
		wantNoContent(t, h.do(session(w.admin), "DELETE", "/props/2147483000", ""))
		if h.propRow(t, prop.ID) == nil {
			t.Error("a forecaster deleted the prop")
		}
	})
	t.Run("204 and the prop is gone", func(t *testing.T) {
		wantNoContent(t, h.do(session(w.admin), "DELETE", path, ""))
		if h.propRow(t, prop.ID) != nil {
			t.Error("the prop is still there")
		}
	})
	t.Run("500 when the database refuses: the prop still has forecasts", func(t *testing.T) {
		kept := w.privateProp(t, h)
		h.DB.CreateForecast(t, w.forecaster.ID, kept.ID, 0.5)
		wantError(t, h.do(session(w.admin), "DELETE", "/props/"+id(kept.ID), ""), 500, "DATABASE_ERROR", "Failed to delete prop")
	})
}

func TestE19UpdatePropOptions(t *testing.T) {
	h := newHarness(t)
	w := newWorld(t, h)
	prop, o := w.privateChoice(t, h, testdb.KindOneOf)
	binary := w.privateProp(t, h)
	path := "/props/" + id(prop.ID) + "/options"
	labels := func(a, b, c string) string {
		return fmt.Sprintf(`{"options":[{"id":%d,"text":%q},{"id":%d,"text":%q},{"id":%d,"text":%q}]}`, o[0].ID, a, o[1].ID, b, o[2].ID, c)
	}

	t.Run("204, labels swapped in one call and stored trimmed", func(t *testing.T) {
		wantNoContent(t, h.do(session(w.admin), "PUT", path, labels("Beta", " Alpha ", "Gamma")))
		if got := h.optionTexts(t, prop.ID); !reflect.DeepEqual(got, []string{"Beta", "Alpha", "Gamma"}) {
			t.Errorf("options = %v", got)
		}
	})
	t.Run("401 anonymous", func(t *testing.T) {
		wantError(t, h.do(nil, "PUT", path, labels("A", "B", "C")), 401, "UNAUTHORIZED", "You must be logged in to edit propositions")
	})
	t.Run("400 with fields for bad labels", func(t *testing.T) {
		wantFieldsError(t, h.do(session(w.admin), "PUT", path, labels("Same", "Same", " ")), 400, "Please fix the validation errors",
			map[string][]string{"options": {"Options cannot be blank", "Options must be unique"}})
	})
	t.Run("404 for a binary prop, an unknown prop and one the caller cannot see", func(t *testing.T) {
		const msg = "Proposition not found or has no options"
		wantError(t, h.do(session(w.admin), "PUT", "/props/"+id(binary.ID)+"/options", labels("A", "B", "C")), 404, "NOT_FOUND", msg)
		wantError(t, h.do(session(w.admin), "PUT", "/props/2147483000/options", labels("A", "B", "C")), 404, "NOT_FOUND", msg)
		wantError(t, h.do(session(w.outsider), "PUT", path, labels("A", "B", "C")), 404, "NOT_FOUND", msg)
	})
	t.Run("404 for a member who can see the options but not write them", func(t *testing.T) {
		wantError(t, h.do(session(w.forecaster), "PUT", path, labels("A", "B", "C")), 404, "NOT_FOUND", "Proposition not found or you cannot edit it")
	})
	t.Run("400 when the ids are not exactly the prop's", func(t *testing.T) {
		const msg = "Options cannot be added or removed; only their labels can change"
		removed := fmt.Sprintf(`{"options":[{"id":%d,"text":"A"},{"id":%d,"text":"B"}]}`, o[0].ID, o[1].ID)
		wantError(t, h.do(session(w.admin), "PUT", path, removed), 400, "VALIDATION_ERROR", msg)
		foreign := fmt.Sprintf(`{"options":[{"id":%d,"text":"A"},{"id":%d,"text":"B"},{"id":2147483000,"text":"C"}]}`, o[0].ID, o[1].ID)
		wantError(t, h.do(session(w.admin), "PUT", path, foreign), 400, "VALIDATION_ERROR", msg)
		if got := h.optionTexts(t, prop.ID); !reflect.DeepEqual(got, []string{"Beta", "Alpha", "Gamma"}) {
			t.Errorf("options = %v", got)
		}
	})
	t.Run("400 Invalid request body without the options member", func(t *testing.T) {
		wantError(t, h.do(session(w.admin), "PUT", path, `{}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(w.admin), "PUT", path, `{"options":"x"}`), 400, "VALIDATION_ERROR", "Invalid request body")
	})
}
