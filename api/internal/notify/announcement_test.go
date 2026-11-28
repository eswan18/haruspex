package notify

import (
	"errors"
	"strings"
	"testing"
)

func TestResolveButtonLink(t *testing.T) {
	tests := []struct {
		link, base, want string
		ok               bool
	}{
		{"/props/suggest", "https://haruspex.test", "https://haruspex.test/props/suggest", true},
		{"/props/suggest", "https://haruspex.test///", "https://haruspex.test/props/suggest", true},
		{"//evil.example/x", "https://haruspex.test", "", false}, // another site to a mail client
		{"https://example.com/a?b=1", "", "https://example.com/a?b=1", true},
		{"https://Example.com", "", "https://example.com/", true},
		{"http://example.com", "", "", false},
		{"props/suggest", "", "", false},
		{"javascript:alert(1)", "", "", false},
		{"", "", "", false},
	}
	for _, tc := range tests {
		got, ok := ResolveButtonLink(tc.link, tc.base)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ResolveButtonLink(%q, %q) = %q, %v; want %q, %v", tc.link, tc.base, got, ok, tc.want, tc.ok)
		}
	}
}

func TestValidateAnnouncementMessages(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	tests := []struct {
		name string
		in   AnnouncementInput
		want string // "" for valid
	}{
		{"valid, no button", AnnouncementInput{Subject: "s", Body: "b"}, ""},
		{"valid with button", AnnouncementInput{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonLink: "/x"}, ""},
		{"blank subject", AnnouncementInput{Subject: "  ", Body: "b"}, "Subject and body are both required"},
		{"blank body", AnnouncementInput{Subject: "s", Body: "\n"}, "Subject and body are both required"},
		{"long subject", AnnouncementInput{Subject: long(201), Body: "b"}, "Subject must be 200 characters or fewer"},
		{"long body", AnnouncementInput{Subject: "s", Body: long(10001)}, "Body must be 10000 characters or fewer"},
		{"label only", AnnouncementInput{Subject: "s", Body: "b", ButtonLabel: "Go"}, "A button needs both a label and a link, or neither"},
		{"link only", AnnouncementInput{Subject: "s", Body: "b", ButtonLink: "/x"}, "A button needs both a label and a link, or neither"},
		{"long label", AnnouncementInput{Subject: "s", Body: "b", ButtonLabel: long(61), ButtonLink: "/x"}, "Button label must be 60 characters or fewer"},
		{"long link", AnnouncementInput{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonLink: "/" + long(2000)}, "Button link must be 2000 characters or fewer"},
		{"bad link", AnnouncementInput{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonLink: "http://x.test"}, "Button link must be a path like /props/suggest or an https:// URL"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateAnnouncement(tc.in, testBase)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) || ve.Message != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLengthsAreUTF16CodeUnits(t *testing.T) {
	// One emoji is two UTF-16 code units: 101 of them is 202 > 200.
	_, err := ValidateAnnouncement(AnnouncementInput{Subject: strings.Repeat("😀", 101), Body: "b"}, testBase)
	if err == nil {
		t.Error("202 code units should exceed the 200 limit")
	}
	if _, err := ValidateAnnouncement(AnnouncementInput{Subject: strings.Repeat("😀", 100), Body: "b"}, testBase); err != nil {
		t.Errorf("200 code units should pass: %v", err)
	}
}

func TestValidateAnnouncementTrims(t *testing.T) {
	a, err := ValidateAnnouncement(AnnouncementInput{Subject: "\t s ", Body: " b\n", ButtonLabel: " Go ", ButtonLink: " /x "}, testBase)
	if err != nil || a.Subject != "s" || a.Body != "b" || a.Button == nil || a.Button.Label != "Go" || a.Button.URL != testBase+"/x" {
		t.Fatalf("got %+v, %v", a, err)
	}
}
