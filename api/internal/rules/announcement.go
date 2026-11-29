package rules

import (
	"fmt"
	"strings"
)

// Limits for the admin's hand-written email (lib/manual-email.ts) and for an
// announcement (lib/announcement.ts), which shares the first two. All are
// counted in UTF-16 code units after trimming (see TextLength).
const (
	SubjectMaxLength     = 200
	BodyMaxLength        = 10_000
	ButtonLabelMaxLength = 60
	ButtonLinkMaxLength  = 2_000
)

// ValidateManualEmail trims the subject and body of the admin's one-to-one
// email and checks them, as sendManualEmail did inline. The error is a
// *ValidationError with the old wording.
func ValidateManualEmail(subject, body string) (trimmedSubject, trimmedBody string, err error) {
	trimmedSubject, trimmedBody = TrimText(subject), TrimText(body)
	if err := checkSubjectAndBody(trimmedSubject, trimmedBody); err != nil {
		return "", "", err
	}
	return trimmedSubject, trimmedBody, nil
}

func checkSubjectAndBody(subject, body string) error {
	if subject == "" || body == "" {
		return &ValidationError{Message: "Subject and body are both required"}
	}
	if TextLength(subject) > SubjectMaxLength {
		return &ValidationError{Message: fmt.Sprintf("Subject must be %d characters or fewer", SubjectMaxLength)}
	}
	if TextLength(body) > BodyMaxLength {
		return &ValidationError{Message: fmt.Sprintf("Body must be %d characters or fewer", BodyMaxLength)}
	}
	return nil
}

// AnnouncementInput is what the admin typed. An empty ButtonLabel or
// ButtonLink is the same as one not given.
type AnnouncementInput struct {
	Subject     string
	Body        string
	ButtonLabel string
	ButtonLink  string
}

// AnnouncementButton is the announcement's one button.
type AnnouncementButton struct {
	Label string
	URL   string
}

// Announcement is a checked announcement, trimmed. Button is nil when the
// admin added none.
type Announcement struct {
	Subject string
	Body    string
	Button  *AnnouncementButton
}

// ResolveButtonLink turns what the admin typed into the absolute URL a button
// points at; ok is false if it cannot be one.
//
// A path ("/props/suggest") is appended to baseURL with its trailing slashes
// removed, so the same text works on staging and production. "//host" is not
// a path: it is another site to a mail client. Anything else must parse as an
// https URL, and comes back normalised as JavaScript's URL.toString() would
// print it (lower-case scheme and host, "/" for an empty path, default port
// dropped, unsafe characters percent-encoded).
//
// One difference from the original: an https URL whose host is not plain
// ASCII is refused, where the original converted it to its "xn--" form. See
// whatwgurl.go.
func ResolveButtonLink(link, baseURL string) (url string, ok bool) {
	if strings.HasPrefix(link, "/") && !strings.HasPrefix(link, "//") {
		return strings.TrimRight(baseURL, "/") + link, true
	}
	parsed, ok := parseWHATWGURL(link, nil)
	if !ok || parsed.opaque || parsed.scheme != "https" {
		return "", false
	}
	return parsed.href(), true
}

// ValidateAnnouncement checks an announcement and trims it. The error is a
// *ValidationError with the old wording; the checks run in the old order.
//
// The button is both halves or neither: a label with nowhere to go, or a link
// with nothing to click, is a mistake and not a choice.
func ValidateAnnouncement(input AnnouncementInput, baseURL string) (Announcement, error) {
	subject := TrimText(input.Subject)
	body := TrimText(input.Body)
	label := TrimText(input.ButtonLabel)
	link := TrimText(input.ButtonLink)

	if err := checkSubjectAndBody(subject, body); err != nil {
		return Announcement{}, err
	}
	if label == "" && link == "" {
		return Announcement{Subject: subject, Body: body}, nil
	}
	if label == "" || link == "" {
		return Announcement{}, &ValidationError{Message: "A button needs both a label and a link, or neither"}
	}
	if TextLength(label) > ButtonLabelMaxLength {
		return Announcement{}, &ValidationError{
			Message: fmt.Sprintf("Button label must be %d characters or fewer", ButtonLabelMaxLength),
		}
	}
	if TextLength(link) > ButtonLinkMaxLength {
		return Announcement{}, &ValidationError{
			Message: fmt.Sprintf("Button link must be %d characters or fewer", ButtonLinkMaxLength),
		}
	}
	url, ok := ResolveButtonLink(link, baseURL)
	// The original also refused an empty result; a resolved link is never
	// empty, so the second test is only its literal port.
	if !ok || url == "" {
		return Announcement{}, &ValidationError{
			Message: "Button link must be a path like /props/suggest or an https:// URL",
		}
	}
	return Announcement{
		Subject: subject,
		Body:    body,
		Button:  &AnnouncementButton{Label: label, URL: url},
	}, nil
}
