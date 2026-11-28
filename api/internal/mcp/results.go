package mcp

import (
	"bytes"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/rules"
)

// The tools' outputs, as lib/mcp/tools.ts built them. Field order is the
// order the old code assigned the members in, so the JSON text a tool
// returns beside its structured content reads as the old JSON.stringify
// output did. Every member is always present; null is a nil pointer.

// named is a competition or category reference.
type named struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// optionResult is one option of a choice prop.
type optionResult struct {
	ID      int64  `json:"id"`
	Text    string `json:"text"`
	Outcome *bool  `json:"outcome"`
	// YourProbability is the caller's own probability for the option.
	YourProbability *float64 `json:"your_probability"`
}

// propResult is one prop in a list.
type propResult struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
	Kind string `json:"kind"`
	// Options is never nil, and always empty from list_props (see
	// listProps).
	Options           []optionResult `json:"options"`
	Competition       *named         `json:"competition"`
	Personal          bool           `json:"personal"`
	Category          *named         `json:"category"`
	ForecastsDueDate  *string        `json:"forecasts_due_date"`
	ResolutionDueDate *string        `json:"resolution_due_date"`
	// Status is open, closed, resolved or voided.
	Status     string `json:"status"`
	Resolution *bool  `json:"resolution"`
}

// propDetail is one prop in full.
type propDetail struct {
	propResult
	Notes *string `json:"notes"`
	// ResolutionNotes says how it was settled, or why it was voided.
	ResolutionNotes *string `json:"resolution_notes"`
	// YourForecast is the caller's own yes/no forecast.
	YourForecast *float64 `json:"your_forecast"`
}

// competitionResult is one competition.
type competitionResult struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	IsPrivate bool   `json:"is_private"`
	// Status is upcoming, forecasts-open, forecasts-closed, ended or
	// private.
	Status             string  `json:"status"`
	ForecastsOpenDate  *string `json:"forecasts_open_date"`
	ForecastsCloseDate *string `json:"forecasts_close_date"`
	EndDate            *string `json:"end_date"`
	YourRole           *string `json:"your_role"`
	CanAddProps        bool    `json:"can_add_props"`
}

type competitionsOutput struct {
	Competitions []competitionResult `json:"competitions"`
}

type categoriesOutput struct {
	Categories []named `json:"categories"`
}

type propsOutput struct {
	Props     []propResult `json:"props"`
	Truncated bool         `json:"truncated"`
}

// isoFormat is JavaScript's Date.prototype.toISOString: UTC, milliseconds,
// "Z". Formatting truncates, as the old driver did when it read a
// microsecond timestamp into a Date.
const isoFormat = "2006-01-02T15:04:05.000Z"

// iso is the old iso(): a date as toISOString, or null.
func iso(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(isoFormat)
	return &s
}

// collapseStatus is the old propStatus(): the five internal statuses become
// the four an agent sees. Open and voided stay, unresolved becomes
// "closed", and the three resolved forms become "resolved".
func collapseStatus(s rules.PropStatus) string {
	switch s {
	case rules.PropStatusOpen:
		return "open"
	case rules.PropStatusVoided:
		return "voided"
	case rules.PropStatusUnresolved:
		return "closed"
	}
	return "resolved"
}

// propStatus is a v_props row's status at now, collapsed.
func propStatus(p ops.VProp, now time.Time) string {
	return collapseStatus(rules.GetPropStatusFromProp(rules.PropDeadlines{
		PropForecastsDueDate:          p.PropForecastsDueDate,
		CompetitionForecastsCloseDate: p.CompetitionForecastsCloseDate,
		CompetitionIsPrivate:          p.CompetitionIsPrivate,
		Resolution:                    p.Resolution,
		ResolutionID:                  p.ResolutionID,
		ResolutionVoided:              p.ResolutionVoided,
	}, now))
}

func nameOr(name *string) string {
	if name == nil {
		return ""
	}
	return *name
}

// propResultFrom is the old propResult(). options may be nil (a list row,
// which never carries them); the output always has a list.
func propResultFrom(p ops.VProp, options []ops.PropOptionSummary, now time.Time) propResult {
	out := propResult{
		ID:                p.PropID,
		Text:              p.PropText,
		Kind:              string(p.PropKind),
		Options:           make([]optionResult, 0, len(options)),
		Personal:          p.PropUserID != nil,
		ForecastsDueDate:  iso(p.PropForecastsDueDate),
		ResolutionDueDate: iso(p.PropResolutionDueDate),
		Status:            propStatus(p, now),
		Resolution:        p.Resolution,
	}
	for _, o := range options {
		out.Options = append(out.Options, optionResult{ID: o.OptionID, Text: o.Text, Outcome: o.Outcome, YourProbability: o.UserForecast})
	}
	if p.CompetitionID != nil {
		out.Competition = &named{ID: *p.CompetitionID, Name: nameOr(p.CompetitionName)}
	}
	if p.CategoryID != nil {
		out.Category = &named{ID: *p.CategoryID, Name: nameOr(p.CategoryName)}
	}
	return out
}

// propDetailFrom is the old propDetail(): the prop, its notes, how it was
// settled and the caller's own forecast.
func propDetailFrom(p ops.PropWithOptions, yourForecast *float64, now time.Time) propDetail {
	return propDetail{
		propResult:      propResultFrom(p.VProp, p.Options, now),
		Notes:           p.PropNotes,
		ResolutionNotes: p.ResolutionNotes,
		YourForecast:    yourForecast,
	}
}

// competitionResultFrom is the old competitionResult().
func competitionResultFrom(c ops.CompetitionWithRole, now time.Time) competitionResult {
	var role *string
	if c.Role != nil {
		r := string(*c.Role)
		role = &r
	}
	return competitionResult{
		ID:        c.ID,
		Name:      c.Name,
		IsPrivate: c.IsPrivate,
		Status: string(rules.GetCompetitionStatus(rules.SeasonDates{
			ForecastsOpenDate: c.ForecastsOpenDate, ForecastsCloseDate: c.ForecastsCloseDate, EndDate: c.EndDate,
		}, now)),
		ForecastsOpenDate:  iso(c.ForecastsOpenDate),
		ForecastsCloseDate: iso(c.ForecastsCloseDate),
		EndDate:            iso(c.EndDate),
		YourRole:           role,
		CanAddProps:        c.CanAddProps,
	}
}

// jsonText is JSON.stringify(v): the data as the second text block of a
// result. Go's encoder escapes U+2028 and U+2029 even with HTML escaping
// off; JavaScript writes them raw, so they are put back.
func jsonText(v any) (string, error) {
	b, err := marshalJS(v)
	if err != nil {
		return "", err
	}
	return string(unescapeLineSeparators(b)), nil
}

// unescapeLineSeparators replaces the escapes \u2028 and \u2029 in JSON text
// with the characters themselves, leaving an escaped backslash followed by
// "u2028" alone.
func unescapeLineSeparators(b []byte) []byte {
	if !bytes.Contains(b, []byte(`\u202`)) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			continue
		}
		if b[i+1] == 'u' && i+5 < len(b) && string(b[i+2:i+5]) == "202" && (b[i+5] == '8' || b[i+5] == '9') {
			if b[i+5] == '8' {
				out = append(out, "\u2028"...)
			} else {
				out = append(out, "\u2029"...)
			}
			i += 5
			continue
		}
		// Any other escape: copy both bytes so an escaped backslash is never
		// mistaken for the start of another escape.
		out = append(out, b[i], b[i+1])
		i++
	}
	return out
}
