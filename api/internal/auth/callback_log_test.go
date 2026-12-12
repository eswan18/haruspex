package auth

import (
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCallbackErrorLogIsBounded(t *testing.T) {
	t.Run("a long error and description are cut in the log, at warn", func(t *testing.T) {
		logs := captureLogs(t)
		s := startSignIn(t, newApp(t), subUser, "/")
		long := strings.Repeat("A", 50_000)
		desc := strings.Repeat("B", 50_000)
		rec := s.callbackQuery("error=" + long + "&error_description=" + desc)
		// What the reader is shown is unchanged (quirk 5): the description,
		// whole.
		if !strings.HasSuffix(location(rec), "/login?error="+desc) {
			t.Fatalf("Location changed: %.80q...", location(rec))
		}
		out := logs.String()
		if strings.Contains(out, strings.Repeat("A", maxLoggedQueryValue+1)) ||
			strings.Contains(out, strings.Repeat("B", maxLoggedQueryValue+1)) {
			t.Fatal("more than the bound was logged")
		}
		if !strings.Contains(out, "[50000 bytes in all]") {
			t.Fatalf("the cut is not marked: %.400s", out)
		}
		if len(out) > 2_000 {
			t.Fatalf("log is %d bytes for one line", len(out))
		}
		if !strings.Contains(out, "level=WARN") || strings.Contains(out, "level=ERROR") {
			t.Fatalf("level: %.400s", out)
		}
	})

	t.Run("a short value is logged whole", func(t *testing.T) {
		logs := captureLogs(t)
		s := startSignIn(t, newApp(t), subUser, "/")
		s.callbackQuery("error=access_denied&error_description=" + url.QueryEscape("User said no"))
		if !strings.Contains(logs.String(), "access_denied") || !strings.Contains(logs.String(), "User said no") {
			t.Fatalf("log = %s", logs.String())
		}
	})
}

func TestLogBounded(t *testing.T) {
	if got := logBounded("short"); got != "short" {
		t.Fatalf("got %q", got)
	}
	exact := strings.Repeat("x", maxLoggedQueryValue)
	if got := logBounded(exact); got != exact {
		t.Fatal("a value of exactly the bound was cut")
	}
	// A cut never splits a character, whichever byte the bound lands on.
	for _, prefix := range []string{"", "x"} {
		value := prefix + strings.Repeat("é", maxLoggedQueryValue) // two bytes each
		head, _, _ := strings.Cut(logBounded(value), "...[")
		if !utf8.ValidString(head) || len(head) > maxLoggedQueryValue || len(head) < maxLoggedQueryValue-1 {
			t.Fatalf("prefix %q: head of %d bytes, valid %v", prefix, len(head), utf8.ValidString(head))
		}
	}
}
