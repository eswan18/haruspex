package auth

import (
	"strings"
	"unicode"
)

const upperHex = "0123456789ABCDEF"

// percentEncode escapes every byte of s that keep does not allow.
func percentEncode(s string, keep func(byte) bool, spaceAsPlus bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case keep(c):
			b.WriteByte(c)
		case c == ' ' && spaceAsPlus:
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(upperHex[c>>4])
			b.WriteByte(upperHex[c&0x0f])
		}
	}
	return b.String()
}

func alphanumeric(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// formEncode is the browser's application/x-www-form-urlencoded serialiser
// (URLSearchParams.toString), which the old code used for the authorize URL
// and the token requests. It differs from url.QueryEscape on "~" (escaped
// here) and "*" (left alone here).
func formEncode(s string) string {
	return percentEncode(s, func(c byte) bool {
		return alphanumeric(c) || c == '*' || c == '-' || c == '.' || c == '_'
	}, true)
}

// encodeURIComponent is JavaScript's function of that name. Cookie values
// were written through it by the framework, and the callback's error
// redirect used it directly.
func encodeURIComponent(s string) string {
	return percentEncode(s, func(c byte) bool {
		return alphanumeric(c) || strings.IndexByte("-_.!~*'()", c) >= 0
	}, false)
}

// jsTrim is JavaScript's String.prototype.trim: Unicode white space and the
// byte-order mark.
func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == 0xFEFF })
}
