package rules

import "testing"

// Ported from lib/attach-options.test.ts. The old tests ran against a
// database; these give the assembly the rows those queries would have
// returned and expect the same summaries.
func TestAttachOptions(t *testing.T) {
	texts := func(list []PropOptionSummary) []string {
		out := make([]string, len(list))
		for i, o := range list {
			out[i] = o.Text
		}
		return out
	}
	floats := func(t *testing.T, got []*float64, want []float64) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %d values, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i] == nil || !closeTo(*got[i], want[i]) {
				t.Errorf("value %d = %v, want %v", i, got[i], want[i])
			}
		}
	}

	t.Run("returns nothing for binary props", func(t *testing.T) {
		if ids := ChoicePropIDs([]PropRef{{PropID: 1, Kind: KindBinary}}); len(ids) != 0 {
			t.Errorf("ChoicePropIDs = %v, want none", ids)
		}
		if m := AttachOptions(nil, nil, nil); len(m) != 0 {
			t.Errorf("AttachOptions = %v, want empty", m)
		}
	})

	t.Run("returns options in position order with user values, averages and outcomes", func(t *testing.T) {
		const prop = int64(5)
		options := []PropOptionRow{
			{OptionID: 11, PropID: prop, Text: "A", Position: 0, Outcome: ptr(false)},
			{OptionID: 12, PropID: prop, Text: "B", Position: 1, Outcome: ptr(false)},
			{OptionID: 13, PropID: prop, Text: "C", Position: 2, Outcome: ptr(true)},
		}
		// Me: 0.5 / 0.3 / 0.2. The other forecaster: 0.1 / 0.1 / 0.8.
		averages := []OptionAverage{{13, 0.5}, {11, 0.3}, {12, 0.2}}
		mine := []OptionProbability{{11, 0.5}, {12, 0.3}, {13, 0.2}}

		summary := AttachOptions(options, averages, mine)[prop]
		if got := texts(summary); !sameStrings(got, []string{"A", "B", "C"}) {
			t.Errorf("texts = %q", got)
		}
		var user, avg []*float64
		for _, o := range summary {
			user = append(user, o.UserForecast)
			avg = append(avg, o.CommunityAverage)
		}
		floats(t, user, []float64{0.5, 0.3, 0.2})
		floats(t, avg, []float64{0.3, 0.2, 0.5})
		for i, want := range []bool{false, false, true} {
			if summary[i].Outcome == nil || *summary[i].Outcome != want {
				t.Errorf("outcome %d = %v, want %v", i, summary[i].Outcome, want)
			}
		}
	})

	t.Run("keys options by prop for several choice props at once", func(t *testing.T) {
		const pair, trio = int64(1), int64(2)
		ids := ChoicePropIDs([]PropRef{{pair, KindOneOf}, {trio, KindAnyOf}, {9, KindBinary}, {pair, KindOneOf}})
		if len(ids) != 2 || ids[0] != pair || ids[1] != trio {
			t.Errorf("ChoicePropIDs = %v, want [1 2]", ids)
		}
		options := []PropOptionRow{
			{OptionID: 21, PropID: pair, Text: "P1", Position: 0},
			{OptionID: 22, PropID: pair, Text: "P2", Position: 1},
			{OptionID: 31, PropID: trio, Text: "T1", Position: 0},
			{OptionID: 32, PropID: trio, Text: "T2", Position: 1},
			{OptionID: 33, PropID: trio, Text: "T3", Position: 2},
		}
		mine := []OptionProbability{{31, 0.9}, {32, 0.4}, {33, 0.1}}
		m := AttachOptions(options, []OptionAverage{{31, 0.9}, {32, 0.4}, {33, 0.1}}, mine)

		if len(m) != 2 {
			t.Fatalf("map has %d props, want 2", len(m))
		}
		if got := texts(m[pair]); !sameStrings(got, []string{"P1", "P2"}) {
			t.Errorf("pair texts = %q", got)
		}
		if m[pair][0].OptionID != 21 || m[pair][1].OptionID != 22 {
			t.Errorf("pair option ids = %d, %d", m[pair][0].OptionID, m[pair][1].OptionID)
		}
		for _, o := range m[pair] {
			if o.UserForecast != nil {
				t.Errorf("pair option %d has a user forecast", o.OptionID)
			}
		}
		if got := texts(m[trio]); !sameStrings(got, []string{"T1", "T2", "T3"}) {
			t.Errorf("trio texts = %q", got)
		}
		var user []*float64
		for i, o := range m[trio] {
			if o.Position != i {
				t.Errorf("trio position %d = %d", i, o.Position)
			}
			user = append(user, o.UserForecast)
		}
		floats(t, user, []float64{0.9, 0.4, 0.1})
	})

	t.Run("leaves user_forecast null for a user without a forecast", func(t *testing.T) {
		options := []PropOptionRow{
			{OptionID: 41, PropID: 7, Text: "A", Position: 0},
			{OptionID: 42, PropID: 7, Text: "B", Position: 1},
		}
		summary := AttachOptions(options, nil, nil)[7]
		if len(summary) != 2 {
			t.Fatalf("summary has %d options, want 2", len(summary))
		}
		for _, o := range summary {
			if o.UserForecast != nil || o.CommunityAverage != nil || o.Outcome != nil {
				t.Errorf("option %d = %+v, want all three null", o.OptionID, o)
			}
		}
	})
}
