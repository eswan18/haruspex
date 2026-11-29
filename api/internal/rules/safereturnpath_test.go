package rules

import "testing"

const returnBase = "https://haruspex.example"

// Ported from lib/safe-return-path.test.ts: all 27 vectors, under their old
// names, then the six inputs of its "never returns something that resolves
// off-site" case, then cases added for the places Go's net/url and the
// browser's parser disagree. Every expectation in the added groups was
// checked against the original function running on Node, and agrees with it
// except the two rows marked DIFFERS, which are the deliberate differences
// described on SafeReturnPath.
func TestSafeReturnPath(t *testing.T) {
	tests := []struct {
		name  string
		input string
		base  string
		want  string
	}{
		// keeps the same-site destination %s
		{"keeps the same-site destination /", "/", returnBase, "/"},
		{"keeps the same-site destination /competitions/3", "/competitions/3", returnBase, "/competitions/3"},
		{"keeps the same-site destination /props?status=open&page=2", "/props?status=open&page=2", returnBase, "/props?status=open&page=2"},
		{"keeps the same-site destination /help#scoring", "/help#scoring", returnBase, "/help#scoring"},
		{"keeps the same-site destination (an absolute same-origin URL is reduced to its path)", returnBase + "/account?tab=1", returnBase, "/account?tab=1"},
		{"keeps the same-site destination standings (a relative path resolves against the root)", "standings", returnBase, "/standings"},

		// sends %s to the home page
		{"sends an absolute URL on another site to the home page", "https://evil.example/", returnBase, "/"},
		{"sends a protocol-relative URL to the home page", "//evil.example/", returnBase, "/"},
		{"sends a backslash host to the home page", `/\evil.example`, returnBase, "/"},
		{"sends a mixed-slash host to the home page", `\/evil.example`, returnBase, "/"},
		{"sends a tab hidden between slashes to the home page", "/\t/evil.example", returnBase, "/"},
		{"sends a newline hidden between slashes to the home page", "/\n/evil.example", returnBase, "/"},
		{"sends a different scheme on the same host to the home page", "http://haruspex.example/", returnBase, "/"},
		{"sends a different port to the home page", "https://haruspex.example:8443/", returnBase, "/"},
		{"sends a lookalike host to the home page", "https://haruspex.example.evil.example/", returnBase, "/"},
		{"sends userinfo before another host to the home page", "https://haruspex.example@evil.example/", returnBase, "/"},
		{"sends a dot segment hiding a double slash to the home page", "/.//evil.example", returnBase, "/"},
		{"sends a same-site URL whose path starts // to the home page", returnBase + "//evil.example", returnBase, "/"},
		{"sends a same-site URL whose path starts /\\ to the home page", returnBase + `/\evil.example`, returnBase, "/"},
		{"sends a parent segment hiding a double slash to the home page", "/a/..//evil.example", returnBase, "/"},
		{"sends a javascript: URL to the home page", "javascript:alert(1)", returnBase, "/"},
		{"sends a data: URL to the home page", "data:text/html,<script>alert(1)</script>", returnBase, "/"},

		// defaults a missing value (%s) to the home page. Go has one missing
		// value where JavaScript had three, so all three rows pass "".
		{"defaults a missing value () to the home page", "", returnBase, "/"},
		{"defaults a missing value (null) to the home page", "", returnBase, "/"},
		{"defaults a missing value (undefined) to the home page", "", returnBase, "/"},

		// returns the home page when the URL cannot be parsed
		{"returns the home page when the URL cannot be parsed (https://)", "https://", returnBase, "/"},
		{"returns the home page when the URL cannot be parsed (bad base)", "/ok", "not a url", "/"},

		// never returns something that resolves off-site
		{"never resolves off-site: //evil.example//", "//evil.example//", returnBase, "/"},
		{"never resolves off-site: /\\/evil.example", `/\/evil.example`, returnBase, "/"},
		{"never resolves off-site: ///evil.example", "///evil.example", returnBase, "/"},
		{"never resolves off-site: /.//evil.example", "/.//evil.example", returnBase, "/"},
		{"never resolves off-site: /./\\evil.example", `/./\evil.example`, returnBase, "/"},
		{"never resolves off-site: a same-site URL with a // path, query and fragment", returnBase + "//evil.example/path?q=1#h", returnBase, "/"},

		// Backslashes: a browser reads each one as a slash.
		{"backslashes only", `\\evil.example`, returnBase, "/"},
		{"a backslash after the scheme", `https:\\evil.example`, returnBase, "/"},
		{"a backslash inside a same-site path becomes a slash", `/a\b`, returnBase, "/a/b"},
		{"a backslash pair deep in the path cannot leave the site", `/a\\b`, returnBase, "/a//b"},
		{"a backslash in the query is data", `/a?x=\\evil`, returnBase, `/a?x=\\evil`},

		// Tabs, newlines and surrounding whitespace: removed before parsing.
		{"a carriage return hidden between slashes", "/\r/evil.example", returnBase, "/"},
		{"a tab before the slashes", "\t//evil.example", returnBase, "/"},
		{"leading spaces before the slashes", "   //evil.example", returnBase, "/"},
		{"a tab inside the scheme", "ht\ttps://evil.example", returnBase, "/"},
		{"a newline inside a same-site path is dropped", "/pro\nps", returnBase, "/props"},
		{"a control character before the slashes", "\x01//evil.example", returnBase, "/"},
		{"surrounding spaces on a same-site path", "  /props  ", returnBase, "/props"},

		// Scheme-relative forms.
		{"a scheme with no slashes and another host", "http:evil.example", returnBase, "/"},
		{"our scheme with no slashes is a relative path", "https:standings", returnBase, "/standings"},
		{"our scheme with one slash is a path", "https:/standings", returnBase, "/standings"},
		{"our scheme with a slash and a backslash is another host", `https:/\evil.example`, returnBase, "/"},
		{"our scheme with three slashes is another host", "https:///evil.example", returnBase, "/"},
		{"the scheme in capitals is still the scheme", "HTTPS://evil.example/", returnBase, "/"},
		{"the scheme in capitals on our own host", "HTTPS://HARUSPEX.EXAMPLE/Props", returnBase, "/Props"},

		// Dot segments, plain and percent-encoded.
		{"an encoded dot segment hiding a double slash", "/%2e//evil.example", returnBase, "/"},
		{"an encoded parent segment hiding a double slash", "/a/%2E%2e//evil.example", returnBase, "/"},
		{"a parent segment that stays on-site", "/a/b/../c", returnBase, "/a/c"},
		{"a parent segment above the root", "/../../props", returnBase, "/props"},
		{"a trailing dot segment keeps the slash", "/a/.", returnBase, "/a/"},
		{"an empty segment that does not lead the path is kept", "/a//b", returnBase, "/a//b"},

		// Ports, hosts and credentials.
		{"the default port is our origin", "https://haruspex.example:443/x", returnBase, "/x"},
		{"a default port with leading zeros is our origin", "https://haruspex.example:0443/x", returnBase, "/x"},
		{"an empty port is our origin", "https://haruspex.example:/x", returnBase, "/x"},
		{"a port that is not a number cannot be parsed", "https://haruspex.example:x/", returnBase, "/"},
		{"a port out of range cannot be parsed", "https://haruspex.example:65536/", returnBase, "/"},
		{"our own host with credentials is our origin", "https://user:pw@haruspex.example/x", returnBase, "/x"},
		{"a percent-encoded host is decoded before comparing", "https://haruspex%2Eexample/x", returnBase, "/x"},
		{"a host with a trailing dot is another host", "https://haruspex.example./x", returnBase, "/"},
		{"a numeric host is another host", "https://2130706433/", returnBase, "/"},
		{"an IPv6 host is another host", "https://[::1]/", returnBase, "/"},
		{"a host with a space cannot be parsed", "https://haruspex.example evil/", returnBase, "/"},
		{"an empty host after credentials cannot be parsed", "https://user@/x", returnBase, "/"},

		// Other schemes.
		{"a mailto: URL", "mailto:someone@example.com", returnBase, "/"},
		{"a file: URL", "file:///etc/passwd", returnBase, "/"},
		// DIFFERS: a blob: URL takes its origin from the URL inside it, so the
		// original let this through and returned "https://haruspex.example/1",
		// an absolute URL where a path was promised. Here it is "/".
		{"a blob: URL of our own origin", "blob:https://haruspex.example/1", returnBase, "/"},
		{"a websocket URL on our host", "wss://haruspex.example/", returnBase, "/"},
		{"something that only looks like a scheme is a path", "1http://evil.example", returnBase, "/1http://evil.example"},

		// Normalisation of what is kept.
		{"a space in the path is encoded", "/a b?c d#e f", returnBase, "/a%20b?c%20d#e%20f"},
		{"non-ASCII in the path is encoded as UTF-8", "/café", returnBase, "/caf%C3%A9"},
		{"an existing percent-encoding is left alone", "/a%20b%2Fc", returnBase, "/a%20b%2Fc"},
		{"a query alone is kept on the root", "?page=2", returnBase, "/?page=2"},
		{"a fragment alone is kept on the root", "#top", returnBase, "/#top"},
		{"an empty query and fragment are dropped", "/a?#", returnBase, "/a"},
		{"a quote in the query is encoded", "/a?q='x'", returnBase, "/a?q=%27x%27"},

		// The base.
		{"a base with a path resolves relative paths beside it", "standings", "https://haruspex.example/app/index", "/app/standings"},
		{"a base with a trailing slash", "/props", returnBase + "/", "/props"},
		{"a base with a port must match the port", "https://haruspex.example/x", "https://haruspex.example:8443", "/"},
		{"a base with a port, matched", "https://haruspex.example:8443/x", "https://haruspex.example:8443", "/x"},
		{"an http base on localhost", "/props", "http://localhost:3000", "/props"},
		{"an empty base", "/ok", "", "/"},
		// DIFFERS: the original resolved against any base the URL class could
		// parse and returned "/ok" here. The base is configuration, and is
		// always http or https.
		{"a base that is not http or https", "/ok", "ftp://haruspex.example", "/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SafeReturnPath(tt.input, tt.base)
			if got != tt.want {
				t.Errorf("SafeReturnPath(%q, %q) = %q, want %q", tt.input, tt.base, got, tt.want)
			}
			// The property the old suite asserted for its last case, here for
			// every case: whatever comes back stays on the base's origin.
			base, ok := parseWHATWGURL(tt.base, nil)
			if !ok || base.opaque {
				return
			}
			again, ok := parseWHATWGURL(got, base)
			if !ok || !again.sameOrigin(base) {
				t.Errorf("result %q resolves off-site", got)
			}
		})
	}
}
