package mcp

import (
	"errors"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/rules"
)

// The status collapse (lib/mcp/tools.ts propStatus): open and voided stay,
// unresolved is "closed", every resolved form is "resolved".
func TestCollapseStatus(t *testing.T) {
	for in, want := range map[rules.PropStatus]string{
		rules.PropStatusOpen:        "open",
		rules.PropStatusVoided:      "voided",
		rules.PropStatusUnresolved:  "closed",
		rules.PropStatusResolvedYes: "resolved",
		rules.PropStatusResolvedNo:  "resolved",
		rules.PropStatusResolved:    "resolved",
	} {
		if got := collapseStatus(in); got != want {
			t.Errorf("%s -> %q, want %q", in, got, want)
		}
	}
}

// Dates are toISOString: UTC, three fraction digits (truncated), Z.
func TestISODates(t *testing.T) {
	loc := time.FixedZone("x", -5*3600)
	d := time.Date(2027, 1, 31, 23, 59, 0, 999_999_000, loc)
	if got := *iso(&d); got != "2027-02-01T04:59:00.999Z" {
		t.Errorf("iso = %s", got)
	}
	whole := time.Date(2027, 1, 31, 23, 59, 0, 0, time.UTC)
	if got := *iso(&whole); got != "2027-01-31T23:59:00.000Z" {
		t.Errorf("iso = %s", got)
	}
	if iso(nil) != nil {
		t.Error("nil date is not null")
	}
}

// The second text block is JSON.stringify of the data: no HTML escaping,
// U+2028 and U+2029 raw, numbers as JavaScript prints them, members in the
// old order.
func TestJSONText(t *testing.T) {
	cases := []struct {
		v    any
		want string
	}{
		{named{ID: 1, Name: "<b>Tom & Jerry</b>"}, `{"id":1,"name":"<b>Tom & Jerry</b>"}`},
		{named{ID: 1, Name: "a\u2028b\u2029c"}, "{\"id\":1,\"name\":\"a\u2028b\u2029c\"}"},
		{named{ID: 1, Name: "a\\u2028b"}, `{"id":1,"name":"a\\u2028b"}`},
		{named{ID: 1, Name: "quote \" and \\ and \n"}, `{"id":1,"name":"quote \" and \\ and \n"}`},
		{optionResult{ID: 3, Text: "x", YourProbability: ptr(0.000001)}, `{"id":3,"text":"x","outcome":null,"your_probability":0.000001}`},
		{optionResult{ID: 3, Text: "x", YourProbability: ptr(1e-7)}, `{"id":3,"text":"x","outcome":null,"your_probability":1e-7}`},
		{optionResult{ID: 3, Text: "x", Outcome: ptr(true), YourProbability: ptr(0.65)}, `{"id":3,"text":"x","outcome":true,"your_probability":0.65}`},
	}
	for _, c := range cases {
		got, err := jsonText(c.v)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("jsonText(%+v)\n got %s\nwant %s", c.v, got, c.want)
		}
	}
}

// A prop row maps as the old propResult did: no competition is null, a
// missing name is "", personal is "has an owner", and the deadlines are the
// prop's own.
func TestPropResultFrom(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	owner := int64(7)
	compID := int64(3)
	catID := int64(1)
	private := true

	personal := propResultFrom(ops.VProp{PropID: 5, PropText: "Mine", PropKind: ops.KindBinary, PropUserID: &owner, PropForecastsDueDate: &past}, nil, now)
	if !personal.Personal || personal.Competition != nil || personal.Category != nil {
		t.Errorf("personal = %+v", personal)
	}
	if personal.Status != "closed" {
		t.Errorf("a personal prop past its own deadline is %q, want closed", personal.Status)
	}
	if personal.Options == nil || len(personal.Options) != 0 {
		t.Errorf("options = %#v, want []", personal.Options)
	}

	inPrivate := propResultFrom(ops.VProp{
		PropID: 6, PropKind: ops.KindOneOf, CompetitionID: &compID, CompetitionIsPrivate: &private,
		CategoryID: &catID, PropForecastsDueDate: &future, CompetitionForecastsCloseDate: &past,
	}, nil, now)
	if inPrivate.Competition == nil || *inPrivate.Competition != (named{ID: 3, Name: ""}) || *inPrivate.Category != (named{ID: 1, Name: ""}) {
		t.Errorf("names = %+v %+v", inPrivate.Competition, inPrivate.Category)
	}
	if inPrivate.Status != "open" {
		t.Errorf("a private competition's prop follows its own deadline: %q", inPrivate.Status)
	}

	resolutionID := int64(9)
	voided := true
	if got := propResultFrom(ops.VProp{ResolutionID: &resolutionID, ResolutionVoided: &voided}, nil, now).Status; got != "voided" {
		t.Errorf("void = %q", got)
	}
	notVoided := false
	if got := propResultFrom(ops.VProp{ResolutionID: &resolutionID, ResolutionVoided: &notVoided}, nil, now).Status; got != "resolved" {
		t.Errorf("choice resolution = %q", got)
	}
}

// Field errors are flattened as the old describeFailure did, in the order
// the old createProp collected them.
func TestDescribeFailure(t *testing.T) {
	err := ops.ValidationFields("Please fix the validation errors", map[string][]string{
		"options":             {"At least 2 options are required"},
		"resolution_due_date": {"Resolution deadline must be in the future", "Resolution deadline must be after forecast deadline"},
		"text":                {"Proposition text must be at least 8 characters long"},
		"forecasts_due_date":  {"Forecast deadline must be in the future"},
	})
	want := "text: Proposition text must be at least 8 characters long; " +
		"forecasts_due_date: Forecast deadline must be in the future; " +
		"resolution_due_date: Resolution deadline must be in the future; " +
		"resolution_due_date: Resolution deadline must be after forecast deadline; " +
		"options: At least 2 options are required"
	if got := describeFailure(err, "fallback"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := describeFailure(ops.Unauthorized("You cannot create personal propositions"), "fallback"); got != "You cannot create personal propositions" {
		t.Errorf("no fields: %q", got)
	}
	if got := describeFailure(errors.New("boom"), "Failed to create proposition"); got != "Failed to create proposition" {
		t.Errorf("not an ops error: %q", got)
	}
}

// Name resolution (lib/mcp/names.ts), the parts that need no database.
func TestPick(t *testing.T) {
	type item struct {
		id   int64
		name string
	}
	idOf := func(i item) int64 { return i.id }
	nameOf := func(i item) string { return i.name }
	items := []item{{1, "Alpha"}, {2, "Beta"}, {12, "Gamma"}, {13, "12"}}
	get := func(r ref) (int64, string) {
		found, problem := pick(items, r, "competition", idOf, nameOf)
		return found.id, problem
	}

	if id, _ := get(ref{isID: true, id: 2}); id != 2 {
		t.Errorf("by id: %d", id)
	}
	if id, _ := get(ref{text: "  aLPHA "}); id != 1 {
		t.Errorf("by name, any case, trimmed: %d", id)
	}
	if id, _ := get(ref{text: "12"}); id != 13 {
		t.Errorf("a digit string is a name first: %d", id)
	}
	if id, _ := get(ref{text: "012"}); id != 12 {
		t.Errorf("then an id: %d", id)
	}
	if _, problem := get(ref{isID: true, id: 99}); problem != `No competition "99". Did you mean: Alpha (id 1), Beta (id 2), Gamma (id 12), 12 (id 13)?` {
		t.Errorf("unknown id: %q", problem)
	}
	if _, problem := get(ref{text: "Delta"}); problem != `No competition "Delta". Did you mean: Alpha (id 1), Beta (id 2), Gamma (id 12), 12 (id 13)?` {
		t.Errorf("unknown name: %q", problem)
	}
	if _, problem := pick([]item{}, ref{text: "x"}, "category", idOf, nameOf); problem != `No category "x", and none exist.` {
		t.Errorf("none: %q", problem)
	}
	dupes := []item{{4, "Q1 tag"}, {5, "q1 TAG"}}
	if _, problem := pick(dupes, ref{text: "Q1 Tag "}, "competition", idOf, nameOf); problem != `"Q1 Tag " matches several competitions: Q1 tag (id 4), q1 TAG (id 5) — pass an id.` {
		t.Errorf("ambiguous: %q", problem)
	}
	var many []item
	for i := int64(1); i <= 11; i++ {
		many = append(many, item{i, "C"})
	}
	if _, problem := pick(many, ref{isID: true, id: 50}, "competition", idOf, nameOf); problem != `No competition "50". Did you mean: C (id 1), C (id 2), C (id 3), C (id 4), C (id 5), C (id 6), C (id 7), C (id 8), C (id 9), C (id 10), …?` {
		t.Errorf("at most ten: %q", problem)
	}
	if lowerJS("\u0130STANBUL") != "i\u0307stanbul" {
		t.Errorf("lowerJS = %q", lowerJS("\u0130STANBUL"))
	}
}
