package rules

import (
	"strings"
	"testing"
)

const announceBase = "https://haruspex.fyi"

// Ported from lib/announcement.test.ts, describe("resolveButtonLink"). The
// rows after the old ones were checked against Node's URL class.
func TestResolveButtonLink(t *testing.T) {
	tests := []struct {
		name   string
		link   string
		base   string
		want   string
		wantOK bool
	}{
		{"resolves a path against the app's address", "/props/suggest", announceBase, "https://haruspex.fyi/props/suggest", true},
		{"resolves a path against the app's address (trailing slash)", "/props/suggest", announceBase + "/", "https://haruspex.fyi/props/suggest", true},
		{"keeps a full https URL", "https://example.com/x?y=1", announceBase, "https://example.com/x?y=1", true},
		{"refuses anything that is not a path or an https URL (http)", "http://example.com", announceBase, "", false},
		{"refuses anything that is not a path or an https URL (javascript)", "javascript:alert(1)", announceBase, "", false},
		{"refuses anything that is not a path or an https URL (//host)", "//evil.example.com", announceBase, "", false},
		{"refuses anything that is not a path or an https URL (relative)", "props/suggest", announceBase, "", false},
		// Not in the old suite.
		{"strips every trailing slash of the base", "/x", announceBase + "///", "https://haruspex.fyi/x", true},
		{"with no base a path stays a path", "/x", "", "/x", true},
		{"does not normalise a path", `/a/../b c\d`, announceBase, `https://haruspex.fyi/a/../b c\d`, true},
		{"normalises a full URL as URL.toString() does", "HTTPS://Example.COM", announceBase, "https://example.com/", true},
		{"drops the default port and resolves dot segments", "https://example.com:443/a/../b", announceBase, "https://example.com/b", true},
		{"keeps another port", "https://example.com:8443/", announceBase, "https://example.com:8443/", true},
		{"encodes spaces", "https://example.com/a b?c d#e f", announceBase, "https://example.com/a%20b?c%20d#e%20f", true},
		{"keeps an empty query and fragment", "https://example.com/?#", announceBase, "https://example.com/?#", true},
		{"accepts https with no slashes, as a browser does", "https:example.com", announceBase, "https://example.com/", true},
		{"turns backslashes into slashes", `https:\\example.com\a`, announceBase, "https://example.com/a", true},
		{"keeps credentials", "https://u:p@example.com/", announceBase, "https://u:p@example.com/", true},
		{"canonicalises a numeric host", "https://127.1/", announceBase, "https://127.0.0.1/", true},
		{"canonicalises an IPv6 host", "https://[2001:DB8:0:0:0:0:0:1]/", announceBase, "https://[2001:db8::1]/", true},
		{"refuses https with no host", "https://", announceBase, "", false},
		{"refuses a bad port", "https://example.com:x/", announceBase, "", false},
		{"refuses mailto", "mailto:someone@example.com", announceBase, "", false},
		{"refuses an empty link", "", announceBase, "", false},
		// DIFFERS from the original, which returned "https://xn--bcher-kva.example/".
		{"refuses a host that is not ASCII", "https://bücher.example/", announceBase, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ResolveButtonLink(tt.link, tt.base)
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("ResolveButtonLink(%q) = %q, %v; want %q, %v", tt.link, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// Ported from describe("validateAnnouncement").
func TestValidateAnnouncement(t *testing.T) {
	valid := func(mod func(*AnnouncementInput)) AnnouncementInput {
		in := AnnouncementInput{Subject: " Ideas for 2027 ", Body: " Send us props. "}
		if mod != nil {
			mod(&in)
		}
		return in
	}
	const (
		required = "Subject and body are both required"
		half     = "A button needs both a label and a link, or neither"
		badLink  = "Button link must be a path like /props/suggest or an https:// URL"
	)
	tests := []struct {
		name       string
		in         AnnouncementInput
		wantError  string
		wantButton *AnnouncementButton
	}{
		{name: "trims and accepts an announcement with no button", in: valid(nil)},
		{name: "treats a blank label and link as no button",
			in: valid(func(a *AnnouncementInput) { a.ButtonLabel = "  " })},
		{name: "accepts a button with both halves",
			in:         valid(func(a *AnnouncementInput) { a.ButtonLabel, a.ButtonLink = "Suggest a prop", "/props/suggest" }),
			wantButton: &AnnouncementButton{Label: "Suggest a prop", URL: "https://haruspex.fyi/props/suggest"}},
		{name: "refuses half a button (label only)",
			in: valid(func(a *AnnouncementInput) { a.ButtonLabel = "Go" }), wantError: half},
		{name: "refuses half a button (link only)",
			in: valid(func(a *AnnouncementInput) { a.ButtonLink = "/props/suggest" }), wantError: half},
		{name: "refuses a link that is not a path or an https URL",
			in:        valid(func(a *AnnouncementInput) { a.ButtonLabel, a.ButtonLink = "Go", "http://example.com" }),
			wantError: badLink},
		{name: "refuses an empty subject or body (subject)",
			in: valid(func(a *AnnouncementInput) { a.Subject = "  " }), wantError: required},
		{name: "refuses an empty subject or body (body)",
			in: valid(func(a *AnnouncementInput) { a.Body = "" }), wantError: required},
		// Not in the old suite: the limits and their wording.
		{name: "accepts a subject of exactly 200",
			in: valid(func(a *AnnouncementInput) { a.Subject = strings.Repeat("x", 200) })},
		{name: "refuses a subject of 201",
			in:        valid(func(a *AnnouncementInput) { a.Subject = strings.Repeat("x", 201) }),
			wantError: "Subject must be 200 characters or fewer"},
		{name: "refuses a body of 10001",
			in:        valid(func(a *AnnouncementInput) { a.Body = strings.Repeat("x", 10001) }),
			wantError: "Body must be 10000 characters or fewer"},
		{name: "refuses a label of 61",
			in:        valid(func(a *AnnouncementInput) { a.ButtonLabel, a.ButtonLink = strings.Repeat("x", 61), "/x" }),
			wantError: "Button label must be 60 characters or fewer"},
		{name: "refuses a link of 2001",
			in:        valid(func(a *AnnouncementInput) { a.ButtonLabel, a.ButtonLink = "Go", "/"+strings.Repeat("x", 2000) }),
			wantError: "Button link must be 2000 characters or fewer"},
		{name: "trims the label and the link",
			in:         valid(func(a *AnnouncementInput) { a.ButtonLabel, a.ButtonLink = " Go ", " /x " }),
			wantButton: &AnnouncementButton{Label: "Go", URL: "https://haruspex.fyi/x"}},
		{name: "checks the subject before the button",
			in: valid(func(a *AnnouncementInput) {
				a.Subject, a.ButtonLabel = strings.Repeat("x", 201), "Go"
			}),
			wantError: "Subject must be 200 characters or fewer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateAnnouncement(tt.in, announceBase)
			if tt.wantError != "" {
				if err == nil || err.Error() != tt.wantError {
					t.Fatalf("err = %v, want %q", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected refusal: %v", err)
			}
			if got.Subject != TrimText(tt.in.Subject) || got.Body != TrimText(tt.in.Body) {
				t.Errorf("subject, body = %q, %q", got.Subject, got.Body)
			}
			switch {
			case tt.wantButton == nil && got.Button != nil:
				t.Errorf("button = %+v, want none", *got.Button)
			case tt.wantButton != nil && (got.Button == nil || *got.Button != *tt.wantButton):
				t.Errorf("button = %+v, want %+v", got.Button, *tt.wantButton)
			}
		})
	}
}

// sendManualEmail's inline checks (lib/db_actions/admin-email.ts); the old
// suite tested them through the action.
func TestValidateManualEmail(t *testing.T) {
	tests := []struct {
		name      string
		subject   string
		body      string
		wantError string
	}{
		{"trims and accepts", " Hello ", " A note. ", ""},
		{"refuses an empty subject", "  ", "A note.", "Subject and body are both required"},
		{"refuses an empty body", "Hello", "\n", "Subject and body are both required"},
		{"accepts a subject of exactly 200", strings.Repeat("x", 200), "A note.", ""},
		{"refuses a subject of 201", strings.Repeat("x", 201), "A note.", "Subject must be 200 characters or fewer"},
		{"accepts a body of exactly 10000", "Hello", strings.Repeat("x", 10000), ""},
		{"refuses a body of 10001", "Hello", strings.Repeat("x", 10001), "Body must be 10000 characters or fewer"},
		{"counts after trimming", " " + strings.Repeat("x", 200) + " ", "A note.", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			subject, body, err := ValidateManualEmail(tt.subject, tt.body)
			if tt.wantError != "" {
				if err == nil || err.Error() != tt.wantError {
					t.Fatalf("err = %v, want %q", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected refusal: %v", err)
			}
			if subject != TrimText(tt.subject) || body != TrimText(tt.body) {
				t.Errorf("got %q, %q", subject, body)
			}
		})
	}
}
