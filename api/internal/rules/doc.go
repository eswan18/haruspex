// Package rules holds the pure business rules of Haruspex: prop status, prop
// kinds, forecast and resolution validation, the reference scoring functions,
// leaderboard ranking, calibration, competition status, write access and the
// validation limits of the admin-written texts.
//
// Nothing here does I/O and nothing here imports anything but the standard
// library. The rules were ported from the TypeScript in lib/*.ts, which
// remains the authority; where JavaScript semantics are observable (string
// length, trimming, millisecond dates, floating-point evaluation order, URL
// parsing) the code says which semantics it matches and why.
package rules

import (
	"strings"
	"time"
)

// ValidationError is a refusal a user will read. Message is the exact wording
// of the old application; Field names the form field it belongs to, or is
// empty when the old code did not attribute it to one.
type ValidationError struct {
	Field   string
	Message string
}

// Error returns the user-visible message, unchanged.
func (e *ValidationError) Error() string { return e.Message }

// ErrorSeparator joins several validation messages into the single string the
// old actions returned (validationErrors.join("; ")).
const ErrorSeparator = "; "

// isJSWhitespace reports whether r is stripped by JavaScript's
// String.prototype.trim: ECMAScript WhiteSpace plus LineTerminator. It is not
// unicode.IsSpace: JavaScript trims U+FEFF and does not trim U+0085, and Go
// does the opposite.
func isJSWhitespace(r rune) bool {
	switch r {
	case 0x0009, 0x000A, 0x000B, 0x000C, 0x000D, 0x0020, 0x00A0, 0x1680,
		0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// TrimText trims s exactly as JavaScript's String.prototype.trim does. Every
// text the old application validated was trimmed that way first, so what is
// stored and what is counted against a limit depend on it.
func TrimText(s string) string {
	return strings.TrimFunc(s, isJSWhitespace)
}

// TextLength is the length of s as the old application counted it: UTF-16
// code units (JavaScript's String.length), so a character outside the Basic
// Multilingual Plane, such as most emoji, counts as two.
//
// Every length limit in this package uses it. The browser forms carried over
// from the old application count the same way, so a text the form accepts is
// never refused by the server and the reverse; counting runes here would let
// the two disagree. An invalid UTF-8 byte counts as one unit, which is what
// it becomes (U+FFFD) when JSON is decoded.
func TextLength(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// millis is the instant as JavaScript's Date holds it: whole milliseconds
// since the epoch. The old application compared deadlines as Dates, and both
// sides had already lost their sub-millisecond part (the Postgres driver
// truncates timestamptz microseconds when it builds a Date, and new Date()
// is a millisecond clock). Comparing at full precision here would make a
// deadline of 12:00:00.000500 still open at 12:00:00.000200, where the old
// application had already closed it.
func millis(t time.Time) int64 { return t.UnixMilli() }
