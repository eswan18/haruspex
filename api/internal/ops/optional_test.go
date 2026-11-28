package ops_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
)

func TestOptionalTellsAbsentFromNull(t *testing.T) {
	type body struct {
		Name ops.Optional[string]    `json:"name,omitempty"`
		End  ops.Optional[time.Time] `json:"end,omitempty"`
		N    ops.Optional[int64]     `json:"n,omitempty"`
	}
	var b body
	if err := json.Unmarshal([]byte(`{"name":null,"end":"2031-01-31T23:59:00-05:00"}`), &b); err != nil {
		t.Fatal(err)
	}
	if !b.Name.Set || !b.Name.Null || b.Name.Ptr() != nil {
		t.Errorf("null member: %+v", b.Name)
	}
	if !b.End.Set || b.End.Null || !b.End.Value.Equal(time.Date(2031, 2, 1, 4, 59, 0, 0, time.UTC)) || b.End.Ptr() == nil {
		t.Errorf("present member: %+v", b.End)
	}
	if b.N.Set || b.N.Null || b.N.Ptr() != nil {
		t.Errorf("absent member: %+v", b.N)
	}

	// A wrong JSON type, and a date with no offset, are decode errors.
	for _, bad := range []string{`{"name":7}`, `{"end":"2031-01-31T23:59:00"}`, `{"end":"2031-01-31"}`, `{"n":"7"}`, `{"n":1.5}`} {
		var b body
		if err := json.Unmarshal([]byte(bad), &b); err == nil {
			t.Errorf("%s decoded without error", bad)
		}
	}

	if s := ops.Some("x"); !s.Set || s.Null || *s.Ptr() != "x" {
		t.Errorf("Some: %+v", s)
	}
	if n := ops.Null[string](); !n.Set || !n.Null {
		t.Errorf("Null: %+v", n)
	}
}

func TestWireTypesAreOrderedBySectionNumber(t *testing.T) {
	var sections []string
	for _, wt := range ops.WireTypes() {
		if len(sections) == 0 || sections[len(sections)-1] != wt.Section {
			sections = append(sections, wt.Section)
		}
	}
	want := []string{"3.1 Enums and the envelope", "3.2 Small shared shapes", "3.3 Competitions and members",
		"3.4 Props and options", "3.5 Forecasts", "3.6 Resolutions", "3.7 Categories", "3.8 Users and stats",
		"3.9 Suggested props", "3.10 Feature flags", "3.11 Notification preferences", "3.12 Scores",
		"3.13 Announcements and email", "3.14 Session and shell"}
	if len(sections) < len(want) {
		t.Fatalf("sections = %v", sections)
	}
	seen := map[string]bool{}
	for _, s := range sections {
		if seen[s] {
			t.Errorf("section %q appears twice: %v", s, sections)
		}
		seen[s] = true
	}
	for i, w := range want {
		if sections[i] != w {
			t.Errorf("sections = %v, want them to start %v", sections, want)
			break
		}
	}
}
