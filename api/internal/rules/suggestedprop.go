package rules

import "fmt"

// Limits for a reader's prop suggestion. Ported from lib/suggested-prop.ts.
// All are counted in UTF-16 code units after trimming (see TextLength).
const (
	ClaimMinLength = 8
	ClaimMaxLength = 500
	NotesMaxLength = 500
)

// Suggestion is a checked suggestion, trimmed and ready to store.
type Suggestion struct {
	Prop string
	// Notes is nil when the reader gave none: blank notes are absent notes,
	// not empty ones.
	Notes *string
}

// CheckSuggestion trims a suggestion and checks it against the limits. On a
// refusal the error is a *ValidationError whose Field is "prop" or "notes".
//
// The wording says "under 500" but the limit is inclusive: exactly 500 is
// accepted, as it always was.
func CheckSuggestion(prop string, notes *string) (Suggestion, error) {
	claim := TrimText(prop)
	var trimmedNotes *string
	if notes != nil {
		if n := TrimText(*notes); n != "" {
			trimmedNotes = &n
		}
	}

	if TextLength(claim) < ClaimMinLength {
		return Suggestion{}, &ValidationError{
			Field:   "prop",
			Message: fmt.Sprintf("Say a little more — at least %d characters", ClaimMinLength),
		}
	}
	if TextLength(claim) > ClaimMaxLength {
		return Suggestion{}, &ValidationError{
			Field:   "prop",
			Message: fmt.Sprintf("Keep the claim under %d characters", ClaimMaxLength),
		}
	}
	if trimmedNotes != nil && TextLength(*trimmedNotes) > NotesMaxLength {
		return Suggestion{}, &ValidationError{
			Field:   "notes",
			Message: fmt.Sprintf("Keep the notes under %d characters", NotesMaxLength),
		}
	}
	return Suggestion{Prop: claim, Notes: trimmedNotes}, nil
}
