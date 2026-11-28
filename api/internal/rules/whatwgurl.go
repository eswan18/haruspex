package rules

import (
	"net/netip"
	"strconv"
	"strings"
)

// The old application parsed URLs with JavaScript's URL class, the WHATWG URL
// parser that browsers use. Go's net/url is an RFC 3986 parser and disagrees
// with it exactly where it matters for safety: a browser treats "\" as "/",
// drops tabs and newlines anywhere in the string, ignores extra slashes after
// "https:", and resolves "/.//host" to a path beginning "//". So this file is
// a small WHATWG parser for http and https URLs, enough for the two callers
// here (SafeReturnPath and ResolveButtonLink), and net/url is not used.
//
// What is deliberately not implemented:
//   - Schemes other than http and https are recognised but not parsed: the
//     result is marked opaque. Both callers treat that as "not ours".
//   - Internationalised host names. The WHATWG parser maps them to ASCII with
//     UTS 46, which needs tables the standard library does not carry. A host
//     that is not ASCII after percent-decoding is a parse failure here.
//   - Validation of "xn--" labels; they pass through lower-cased.

// whatwgURL is a parsed http or https URL, or (opaque) a marker for any other
// scheme.
type whatwgURL struct {
	scheme   string
	opaque   bool
	username string
	password string
	host     string
	port     string // "" when absent or the scheme's default
	path     []string
	query    *string
	fragment *string
}

// parseWHATWGURL parses input, against base when it is relative. base must be
// a parsed http or https URL, or nil. The second result is false where the
// WHATWG parser would fail (and new URL() would throw).
func parseWHATWGURL(input string, base *whatwgURL) (*whatwgURL, bool) {
	// Leading and trailing C0 controls and spaces are stripped, then every
	// tab and newline is removed wherever it is.
	s := strings.TrimFunc(input, func(r rune) bool { return r <= 0x20 })
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, s)

	scheme, rest, hasScheme := splitScheme(s)
	if !hasScheme {
		if base == nil || base.opaque {
			return nil, false
		}
		return parseRelative(&whatwgURL{scheme: base.scheme}, s, base)
	}
	if scheme != "http" && scheme != "https" {
		return &whatwgURL{scheme: scheme, opaque: true}, true
	}
	u := &whatwgURL{scheme: scheme}
	// "https:path" with a base of the same scheme is a relative reference;
	// only an exact "//" makes it absolute. Anything else with a special
	// scheme is absolute however many slashes or backslashes follow.
	if base != nil && !base.opaque && base.scheme == scheme && !strings.HasPrefix(rest, "//") {
		return parseRelative(u, rest, base)
	}
	return parseAuthority(u, strings.TrimLeft(rest, `/\`))
}

// splitScheme finds a leading "scheme:" (an ASCII letter, then letters,
// digits, "+", "-" or "."), lower-cases it and returns what follows.
func splitScheme(s string) (scheme, rest string, ok bool) {
	if s == "" || !isASCIIAlpha(s[0]) {
		return "", s, false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case isASCIIAlpha(c) || isASCIIDigit(c) || c == '+' || c == '-' || c == '.':
		case c == ':':
			return strings.ToLower(s[:i]), s[i+1:], true
		default:
			return "", s, false
		}
	}
	return "", s, false
}

func isASCIIAlpha(c byte) bool { return (c|0x20) >= 'a' && (c|0x20) <= 'z' }
func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }
func isASCIIHex(c byte) bool {
	return isASCIIDigit(c) || ((c|0x20) >= 'a' && (c|0x20) <= 'f')
}

// parseRelative resolves s, which has no authority of its own unless it
// starts with two slashes (of either kind), against base.
func parseRelative(u *whatwgURL, s string, base *whatwgURL) (*whatwgURL, bool) {
	if s != "" && (s[0] == '/' || s[0] == '\\') {
		if len(s) > 1 && (s[1] == '/' || s[1] == '\\') {
			// "//host", "/\host", "\/host", "\\host": another authority.
			return parseAuthority(u, strings.TrimLeft(s, `/\`))
		}
		u.username, u.password, u.host, u.port = base.username, base.password, base.host, base.port
		u.parseTail(s[1:], true)
		return u, true
	}

	u.username, u.password, u.host, u.port = base.username, base.password, base.host, base.port
	u.path = append([]string(nil), base.path...)
	u.query = base.query
	switch {
	case s == "":
	case s[0] == '?' || s[0] == '#':
		u.parseTail(s, false)
	default:
		u.query = nil
		if len(u.path) > 0 {
			u.path = u.path[:len(u.path)-1]
		}
		u.parseTail(s, true)
	}
	return u, true
}

// parseAuthority parses "[userinfo@]host[:port]" and then the rest. s starts
// just after the slashes.
func parseAuthority(u *whatwgURL, s string) (*whatwgURL, bool) {
	end := strings.IndexAny(s, `/\?#`)
	if end < 0 {
		end = len(s)
	}
	auth, tail := s[:end], s[end:]

	// Everything up to the last "@" is userinfo; earlier "@"s are data.
	if at := strings.LastIndexByte(auth, '@'); at >= 0 {
		userinfo := auth[:at]
		auth = auth[at+1:]
		if auth == "" {
			return nil, false
		}
		user, pass, _ := strings.Cut(userinfo, ":")
		u.username = percentEncode(user, userinfoEncodeSet)
		u.password = percentEncode(pass, userinfoEncodeSet)
	}

	hostPart, portPart, hasPort := auth, "", false
	inBrackets := false
	for i := 0; i < len(auth); i++ {
		switch c := auth[i]; {
		case c == '[':
			inBrackets = true
		case c == ']':
			inBrackets = false
		case c == ':' && !inBrackets:
			hostPart, portPart, hasPort = auth[:i], auth[i+1:], true
		}
		if hasPort {
			break
		}
	}
	if hostPart == "" {
		return nil, false
	}
	host, ok := parseHost(hostPart)
	if !ok {
		return nil, false
	}
	u.host = host

	if hasPort && portPart != "" {
		port := 0
		for i := 0; i < len(portPart); i++ {
			if !isASCIIDigit(portPart[i]) {
				return nil, false
			}
			port = port*10 + int(portPart[i]-'0')
			if port > 65535 {
				return nil, false
			}
		}
		if port != defaultPort(u.scheme) {
			u.port = strconv.Itoa(port)
		}
	}

	// A special URL always has a path: one leading slash is the separator
	// after the authority, and with none at all the path is still "/".
	if tail != "" && (tail[0] == '/' || tail[0] == '\\') {
		tail = tail[1:]
	}
	u.parseTail(tail, true)
	return u, true
}

func defaultPort(scheme string) int {
	if scheme == "http" {
		return 80
	}
	return 443
}

// parseTail parses "path?query#fragment". With runPath false the path is left
// as it is and s starts at "?" or "#".
func (u *whatwgURL) parseTail(s string, runPath bool) {
	if i := strings.IndexByte(s, '#'); i >= 0 {
		fragment := percentEncode(s[i+1:], fragmentEncodeSet)
		u.fragment = &fragment
		s = s[:i]
	}
	if i := strings.IndexByte(s, '?'); i >= 0 {
		query := percentEncode(s[i+1:], specialQueryEncodeSet)
		u.query = &query
		s = s[:i]
	}
	if runPath {
		u.appendPath(s)
	}
}

// appendPath is the WHATWG path state for a special URL: segments are
// separated by "/" or "\", "." and ".." (and their "%2e" spellings) are
// resolved, and an empty segment is kept, which is how "/.//host" comes to
// have the path "//host".
func (u *whatwgURL) appendPath(p string) {
	start := 0
	for i := 0; i <= len(p); i++ {
		atEnd := i == len(p)
		if !atEnd && p[i] != '/' && p[i] != '\\' {
			continue
		}
		segment := p[start:i]
		start = i + 1
		switch {
		case isDoubleDotSegment(segment):
			if len(u.path) > 0 {
				u.path = u.path[:len(u.path)-1]
			}
			if atEnd {
				u.path = append(u.path, "")
			}
		case isSingleDotSegment(segment):
			if atEnd {
				u.path = append(u.path, "")
			}
		default:
			u.path = append(u.path, percentEncode(segment, pathEncodeSet))
		}
	}
}

func isSingleDotSegment(s string) bool {
	return s == "." || strings.EqualFold(s, "%2e")
}

func isDoubleDotSegment(s string) bool {
	switch strings.ToLower(s) {
	case "..", ".%2e", "%2e.", "%2e%2e":
		return true
	}
	return false
}

// The WHATWG percent-encode sets, as the ASCII characters each adds to the C0
// control set (controls and everything above "~" are always encoded).
const (
	fragmentEncodeSet     = " \"<>`"
	queryEncodeSet        = " \"#<>"
	specialQueryEncodeSet = queryEncodeSet + "'"
	pathEncodeSet         = queryEncodeSet + "?^`{}"
	userinfoEncodeSet     = pathEncodeSet + "/:;=@[\\]|"
)

// percentEncode UTF-8 percent-encodes the characters of s that are in the
// set. An existing "%" is left alone, as the WHATWG parser leaves it.
func percentEncode(s, set string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for _, r := range s {
		if r >= 0x20 && r < 0x7F && !strings.ContainsRune(set, r) {
			b.WriteRune(r)
			continue
		}
		// An invalid byte arrives here as U+FFFD, which is what a JavaScript
		// string would have held in its place.
		for _, c := range []byte(string(r)) {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0F])
		}
	}
	return b.String()
}

// parseHost is the WHATWG host parser for a special URL, less the parts
// listed at the top of the file. It returns the serialised host.
func parseHost(h string) (string, bool) {
	if h[0] == '[' {
		if h[len(h)-1] != ']' {
			return "", false
		}
		return parseIPv6Host(h[1 : len(h)-1])
	}

	decoded := make([]byte, 0, len(h))
	for i := 0; i < len(h); i++ {
		if h[i] == '%' && i+2 < len(h) && isASCIIHex(h[i+1]) && isASCIIHex(h[i+2]) {
			v, _ := strconv.ParseUint(h[i+1:i+3], 16, 8)
			decoded = append(decoded, byte(v))
			i += 2
			continue
		}
		decoded = append(decoded, h[i])
	}
	for i, c := range decoded {
		if c >= 0x80 {
			return "", false // an internationalised name; see the top of the file
		}
		if c <= 0x20 || c == 0x7F || strings.IndexByte("#/:<>?@[\\]^|%", c) >= 0 {
			return "", false
		}
		if c >= 'A' && c <= 'Z' {
			decoded[i] = c + 0x20
		}
	}
	host := string(decoded)
	if host == "" {
		return "", false
	}
	if endsInNumber(host) {
		return parseIPv4Host(host)
	}
	return host, true
}

// endsInNumber is the WHATWG test for "this host must be an IPv4 address":
// its last label (ignoring one trailing dot) is all digits or is a number in
// the 0x / leading-zero notations.
func endsInNumber(host string) bool {
	parts := strings.Split(host, ".")
	if parts[len(parts)-1] == "" {
		if len(parts) == 1 {
			return false
		}
		parts = parts[:len(parts)-1]
	}
	last := parts[len(parts)-1]
	if last != "" && strings.Trim(last, "0123456789") == "" {
		return true
	}
	_, ok := parseIPv4Number(last)
	return ok
}

// parseIPv4Number reads one part of an IPv4 address: decimal, octal with a
// leading 0, or hexadecimal with 0x. Values too large for any address are
// reported as a failure.
func parseIPv4Number(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	radix := uint64(10)
	switch {
	case len(s) >= 2 && (s[:2] == "0x" || s[:2] == "0X"):
		s, radix = s[2:], 16
	case len(s) >= 2 && s[0] == '0':
		s, radix = s[1:], 8
	}
	var n uint64
	for i := 0; i < len(s); i++ {
		var d uint64
		switch c := s[i]; {
		case isASCIIDigit(c):
			d = uint64(c - '0')
		case (c|0x20) >= 'a' && (c|0x20) <= 'f':
			d = uint64(c|0x20-'a') + 10
		default:
			return 0, false
		}
		if d >= radix {
			return 0, false
		}
		n = n*radix + d
		if n > 1<<32 {
			return 0, false
		}
	}
	return n, true
}

func parseIPv4Host(host string) (string, bool) {
	parts := strings.Split(host, ".")
	if parts[len(parts)-1] == "" && len(parts) > 1 {
		parts = parts[:len(parts)-1]
	}
	if len(parts) > 4 {
		return "", false
	}
	numbers := make([]uint64, len(parts))
	for i, part := range parts {
		n, ok := parseIPv4Number(part)
		if !ok {
			return "", false
		}
		numbers[i] = n
	}
	last := numbers[len(numbers)-1]
	limit := uint64(1) << (8 * uint(5-len(numbers)))
	if last >= limit {
		return "", false
	}
	addr := last
	for i, n := range numbers[:len(numbers)-1] {
		if n > 255 {
			return "", false
		}
		addr += n << (8 * uint(3-i))
	}
	return strconv.FormatUint(addr>>24, 10) + "." +
		strconv.FormatUint(addr>>16&0xFF, 10) + "." +
		strconv.FormatUint(addr>>8&0xFF, 10) + "." +
		strconv.FormatUint(addr&0xFF, 10), true
}

// parseIPv6Host parses the inside of "[...]" and serialises it the WHATWG
// way: lower-case hex, the first longest run of two or more zero pieces
// compressed, never a dotted IPv4 tail.
func parseIPv6Host(s string) (string, bool) {
	if strings.ContainsRune(s, '%') {
		return "", false // netip would accept a zone; a URL may not have one
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || !addr.Is6() {
		return "", false
	}
	raw := addr.As16()
	var pieces [8]uint16
	for i := range pieces {
		pieces[i] = uint16(raw[2*i])<<8 | uint16(raw[2*i+1])
	}
	bestStart, bestLen := -1, 1
	for i := 0; i < 8; {
		if pieces[i] != 0 {
			i++
			continue
		}
		j := i
		for j < 8 && pieces[j] == 0 {
			j++
		}
		if j-i > bestLen {
			bestStart, bestLen = i, j-i
		}
		i = j
	}
	var b strings.Builder
	b.WriteByte('[')
	for i := 0; i < 8; i++ {
		if i == bestStart {
			if i == 0 {
				b.WriteString("::")
			} else {
				b.WriteByte(':')
			}
			i += bestLen - 1
			continue
		}
		b.WriteString(strconv.FormatUint(uint64(pieces[i]), 16))
		if i != 7 {
			b.WriteByte(':')
		}
	}
	b.WriteByte(']')
	return b.String(), true
}

// sameOrigin compares scheme, host and port, which is what URL.origin
// compares for http and https. An opaque URL has no origin to share.
func (u *whatwgURL) sameOrigin(other *whatwgURL) bool {
	return !u.opaque && !other.opaque &&
		u.scheme == other.scheme && u.host == other.host && u.port == other.port
}

// pathname is URL.pathname.
func (u *whatwgURL) pathname() string {
	return "/" + strings.Join(u.path, "/")
}

// search is URL.search: empty for a missing or empty query.
func (u *whatwgURL) search() string {
	if u.query == nil || *u.query == "" {
		return ""
	}
	return "?" + *u.query
}

// hash is URL.hash: empty for a missing or empty fragment.
func (u *whatwgURL) hash() string {
	if u.fragment == nil || *u.fragment == "" {
		return ""
	}
	return "#" + *u.fragment
}

// href is URL.href (and URL.toString()). Unlike search and hash it keeps an
// empty query or fragment: "https://a/?" stays "https://a/?".
func (u *whatwgURL) href() string {
	var b strings.Builder
	b.WriteString(u.scheme)
	b.WriteString("://")
	if u.username != "" || u.password != "" {
		b.WriteString(u.username)
		if u.password != "" {
			b.WriteByte(':')
			b.WriteString(u.password)
		}
		b.WriteByte('@')
	}
	b.WriteString(u.host)
	if u.port != "" {
		b.WriteByte(':')
		b.WriteString(u.port)
	}
	b.WriteString(u.pathname())
	if u.query != nil {
		b.WriteByte('?')
		b.WriteString(*u.query)
	}
	if u.fragment != nil {
		b.WriteByte('#')
		b.WriteString(*u.fragment)
	}
	return b.String()
}
