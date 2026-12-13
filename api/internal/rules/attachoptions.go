package rules

// The old lib/attach-options.ts ran three queries and then assembled their
// rows. The queries belong to the store; the assembly is here.

// PropOptionRow is a row of v_prop_options.
type PropOptionRow struct {
	OptionID int64
	PropID   int64
	Text     string
	Position int
	// Outcome is nil while the prop is unresolved and when it is voided.
	Outcome *bool
}

// OptionAverage is an option's community average: AVG(probability) over
// every forecast on the prop. There is none while those are held back.
type OptionAverage struct {
	OptionID         int64
	CommunityAverage float64
}

// PropOptionSummary is one option of a choice prop as the application shows
// it. The JSON names are the old ones.
type PropOptionSummary struct {
	OptionID         int64    `json:"option_id"`
	Text             string   `json:"text"`
	Position         int      `json:"position"`
	Outcome          *bool    `json:"outcome"`
	UserForecast     *float64 `json:"user_forecast"`
	CommunityAverage *float64 `json:"community_average"`
}

// PropRef names a prop and its kind.
type PropRef struct {
	PropID int64
	Kind   PropKind
}

// ChoicePropIDs returns the ids of the choice props among props, each once,
// in first-seen order: the props whose options need loading. Binary props
// have none. The result is never nil.
func ChoicePropIDs(props []PropRef) []int64 {
	ids := []int64{}
	seen := make(map[int64]struct{}, len(props))
	for _, p := range props {
		if !IsChoiceKind(p.Kind) {
			continue
		}
		if _, dup := seen[p.PropID]; dup {
			continue
		}
		seen[p.PropID] = struct{}{}
		ids = append(ids, p.PropID)
	}
	return ids
}

// AttachOptions groups option rows by prop and joins each with its community
// average and the caller's own probability, both nil where there is none
// (nobody has forecast; the caller has not forecast or is anonymous).
//
// The options keep the order they are given in, so pass them ordered by prop
// and position, as the old query did. A prop with no option rows gets no
// entry; callers default to an empty list. Should an option id repeat in
// averages or mine, the last one wins, as it did when the old code built a
// Map from the rows.
func AttachOptions(options []PropOptionRow, averages []OptionAverage, mine []OptionProbability) map[int64][]PropOptionSummary {
	averageByOption := make(map[int64]float64, len(averages))
	for _, a := range averages {
		averageByOption[a.OptionID] = a.CommunityAverage
	}
	mineByOption := make(map[int64]float64, len(mine))
	for _, m := range mine {
		mineByOption[m.OptionID] = m.Probability
	}

	result := make(map[int64][]PropOptionSummary)
	for _, o := range options {
		summary := PropOptionSummary{
			OptionID: o.OptionID,
			Text:     o.Text,
			Position: o.Position,
			Outcome:  o.Outcome,
		}
		if v, ok := mineByOption[o.OptionID]; ok {
			summary.UserForecast = &v
		}
		if v, ok := averageByOption[o.OptionID]; ok {
			summary.CommunityAverage = &v
		}
		result[o.PropID] = append(result[o.PropID], summary)
	}
	return result
}
