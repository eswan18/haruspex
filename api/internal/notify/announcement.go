package notify

import (
	"strings"
	"unicode"
	"unicode/utf16"
)

// AnnouncementContent is a checked, trimmed announcement: the caller (ops) has
// already put it through rules.ValidateAnnouncement.
type AnnouncementContent struct {
	Subject string
	Body    string
	// Button is nil when the admin added none.
	Button *Button
}

// Button is the email's action button; URL is absolute.
type Button struct {
	Label string
	URL   string
}

// TrimJS is JavaScript's String.prototype.trim: Unicode white space and the
// byte order mark.
func TrimJS(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == 0xFEFF })
}

// JSLen is a JavaScript string's length: UTF-16 code units.
func JSLen(s string) int {
	n := 0
	for _, r := range s {
		n += len(utf16.Encode([]rune{r}))
	}
	return n
}
