package notify

import (
	"strings"
	"testing"
)

func TestLengthsAreUTF16CodeUnits(t *testing.T) {
	// One emoji is two UTF-16 code units.
	if n := JSLen(strings.Repeat("😀", 101)); n != 202 {
		t.Errorf("JSLen of 101 emoji = %d, want 202", n)
	}
}

func TestTrimJSTrimsAsJavaScriptDoes(t *testing.T) {
	if got := TrimJS("\ufeff\t a b \n"); got != "a b" {
		t.Errorf("TrimJS = %q", got)
	}
}
