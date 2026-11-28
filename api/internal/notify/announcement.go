package notify

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Limits shared by the two admin-written emails. They are measured after
// trimming, in UTF-16 code units, because the old code measured JavaScript
// string lengths.
const (
	SubjectMaxLength     = 200
	BodyMaxLength        = 10_000
	ButtonLabelMaxLength = 60
	ButtonLinkMaxLength  = 2_000
)

// AnnouncementInput is what the admin typed.
type AnnouncementInput struct {
	Subject, Body, ButtonLabel, ButtonLink string
}

// AnnouncementContent is a checked, trimmed announcement.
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

// ValidationError carries a message a user sees, word for word.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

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

// ResolveButtonLink turns what the admin typed into the absolute URL a button
// points at, or "" and false when it cannot be one. A path ("/props/suggest")
// is resolved against baseURL with its trailing slashes stripped, so the same
// text works on staging and prod; "//host" is another site to a mail client
// and is refused; a full URL must be https.
//
// Approximation: the old code returned `new URL(link).toString()`. This one
// parses with net/url, lower-cases the host and gives an empty path "/", which
// agrees for ordinary URLs but not for exotic ones (IDN hosts are not
// punycoded, "https:host" is refused).
func ResolveButtonLink(link, baseURL string) (string, bool) {
	if strings.HasPrefix(link, "/") && !strings.HasPrefix(link, "//") {
		return strings.TrimRight(baseURL, "/") + link, true
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", false
	}
	u.Host = strings.ToLower(u.Host)
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), true
}

// ValidateAnnouncement checks an announcement and trims it, or says what is
// wrong with it, in the old messages and order. baseURL is APP_BASE_URL. The
// button is both halves or neither.
func ValidateAnnouncement(in AnnouncementInput, baseURL string) (AnnouncementContent, error) {
	subject, body := TrimJS(in.Subject), TrimJS(in.Body)
	label, link := TrimJS(in.ButtonLabel), TrimJS(in.ButtonLink)

	if subject == "" || body == "" {
		return AnnouncementContent{}, &ValidationError{"Subject and body are both required"}
	}
	if JSLen(subject) > SubjectMaxLength {
		return AnnouncementContent{}, &ValidationError{"Subject must be " + strconv.Itoa(SubjectMaxLength) + " characters or fewer"}
	}
	if JSLen(body) > BodyMaxLength {
		return AnnouncementContent{}, &ValidationError{"Body must be " + strconv.Itoa(BodyMaxLength) + " characters or fewer"}
	}
	if label == "" && link == "" {
		return AnnouncementContent{Subject: subject, Body: body}, nil
	}
	if label == "" || link == "" {
		return AnnouncementContent{}, &ValidationError{"A button needs both a label and a link, or neither"}
	}
	if JSLen(label) > ButtonLabelMaxLength {
		return AnnouncementContent{}, &ValidationError{"Button label must be " + strconv.Itoa(ButtonLabelMaxLength) + " characters or fewer"}
	}
	if JSLen(link) > ButtonLinkMaxLength {
		return AnnouncementContent{}, &ValidationError{"Button link must be " + strconv.Itoa(ButtonLinkMaxLength) + " characters or fewer"}
	}
	resolved, ok := ResolveButtonLink(link, baseURL)
	if !ok {
		return AnnouncementContent{}, &ValidationError{"Button link must be a path like /props/suggest or an https:// URL"}
	}
	return AnnouncementContent{Subject: subject, Body: body, Button: &Button{Label: label, URL: resolved}}, nil
}
