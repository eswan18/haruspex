package rules

import (
	"errors"
	"strings"
	"testing"
)

// Ported from lib/suggested-prop.test.ts.
func TestCheckSuggestion(t *testing.T) {
	const fair = "A fair claim."
	tests := []struct {
		name      string
		prop      string
		notes     *string
		wantProp  string
		wantNotes *string
		wantField string
		wantError string
	}{
		{name: "trims the claim and the notes",
			prop: "  A fair claim.  ", notes: ptr("  How to settle. "),
			wantProp: fair, wantNotes: ptr("How to settle.")},
		{name: "reads empty or blank notes as no notes (empty)", prop: fair, notes: ptr(""), wantProp: fair},
		{name: "reads empty or blank notes as no notes (blank)", prop: fair, notes: ptr("   "), wantProp: fair},
		{name: "reads empty or blank notes as no notes (null)", prop: fair, notes: nil, wantProp: fair},
		{name: "refuses a claim that is too short once trimmed (short)", prop: "  short  ",
			wantField: "prop", wantError: "Say a little more — at least 8 characters"},
		{name: "refuses a claim that is too short once trimmed (blank)", prop: "         ",
			wantField: "prop", wantError: "Say a little more — at least 8 characters"},
		{name: "refuses a claim or notes over the limit (claim)", prop: strings.Repeat("x", ClaimMaxLength+1),
			wantField: "prop", wantError: "Keep the claim under 500 characters"},
		{name: "refuses a claim or notes over the limit (notes)", prop: fair, notes: ptr(strings.Repeat("x", NotesMaxLength+1)),
			wantField: "notes", wantError: "Keep the notes under 500 characters"},
		{name: "says which field it refused (prop)", prop: "short",
			wantField: "prop", wantError: "Say a little more — at least 8 characters"},
		{name: "says which field it refused (notes)", prop: fair, notes: ptr(strings.Repeat("x", NotesMaxLength+1)),
			wantField: "notes", wantError: "Keep the notes under 500 characters"},
		{name: "accepts a claim exactly at the limit", prop: strings.Repeat("x", ClaimMaxLength),
			wantProp: strings.Repeat("x", ClaimMaxLength)},
		// Not in the old suite.
		{name: "accepts a claim of exactly 8 characters", prop: "12345678", wantProp: "12345678"},
		{name: "accepts notes exactly at the limit", prop: fair, notes: ptr(strings.Repeat("x", NotesMaxLength)),
			wantProp: fair, wantNotes: ptr(strings.Repeat("x", NotesMaxLength))},
		{name: "counts an emoji as two, as the form does", prop: strings.Repeat(string(rune(0x1F600)), 4),
			wantProp: strings.Repeat(string(rune(0x1F600)), 4)},
		{name: "reports the claim before the notes", prop: "short", notes: ptr(strings.Repeat("x", NotesMaxLength+1)),
			wantField: "prop", wantError: "Say a little more — at least 8 characters"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := CheckSuggestion(tt.prop, tt.notes)
			if tt.wantError != "" {
				var ve *ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("err = %v, want a *ValidationError", err)
				}
				if ve.Field != tt.wantField || ve.Message != tt.wantError {
					t.Errorf("refusal = %q on %q, want %q on %q", ve.Message, ve.Field, tt.wantError, tt.wantField)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected refusal: %v", err)
			}
			if got.Prop != tt.wantProp {
				t.Errorf("prop = %q, want %q", got.Prop, tt.wantProp)
			}
			switch {
			case tt.wantNotes == nil && got.Notes != nil:
				t.Errorf("notes = %q, want none", *got.Notes)
			case tt.wantNotes != nil && (got.Notes == nil || *got.Notes != *tt.wantNotes):
				t.Errorf("notes = %v, want %q", got.Notes, *tt.wantNotes)
			}
		})
	}
}
