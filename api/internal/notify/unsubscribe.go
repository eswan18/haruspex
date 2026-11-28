package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"unicode"
)

// ErrNoSecret is returned when a token is signed or checked with no
// JWT_SECRET. The old code refused too (it threw "JWT_SECRET is not set")
// rather than signing with nothing.
var ErrNoSecret = errors.New("JWT_SECRET is not set")

// Signer signs and verifies the credential in an unsubscribe link.
//
// The token is `<userId>:<type>:<hex HMAC-SHA256 of "<userId>:<type>">`, keyed
// with JWT_SECRET (the same key as impersonation tokens). The format is
// byte-for-byte the old one, because links in mail already sent must keep
// working: there is no expiry, no nonce and no stored state, so a reader who
// finds an old email can still get out of it. Rotating JWT_SECRET
// invalidates every link at once and is the only revocation.
//
// What a token can do is bounded: turn ONE notification off (or back on) for
// ONE reader.
type Signer struct {
	secret string
}

// NewSigner returns a Signer keyed with the JWT secret (config.JWTSecret.
// Reveal()). An empty secret is allowed here and fails at use, as before.
func NewSigner(secret string) Signer { return Signer{secret: secret} }

func (s Signer) mac(data string) (string, error) {
	if s.secret == "" {
		return "", ErrNoSecret
	}
	h := hmac.New(sha256.New, []byte(s.secret))
	h.Write([]byte(data))
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Sign returns the token for one reader and one type. It does not insist the
// type be optional (the old signer did not either: a test signs one for
// admin.manual_email to prove Verify refuses it).
func (s Signer) Sign(userID int64, t Type) (string, error) {
	data := strconv.FormatInt(userID, 10) + ":" + string(t)
	sig, err := s.mac(data)
	if err != nil {
		return "", err
	}
	return data + ":" + sig, nil
}

// Claims is what a verified token names.
type Claims struct {
	UserID int64
	Type   Type
}

// ErrInvalidToken means the token proves nothing: malformed, for mail that
// cannot be turned off, or not signed with the current secret.
var ErrInvalidToken = errors.New("invalid unsubscribe token")

// Verify returns the reader and notification a token names, ErrInvalidToken
// if it proves nothing, or ErrNoSecret if no secret is configured and the
// checks got as far as needing it.
//
// The order is the old one and matters: split on ":" must give exactly three
// parts; the id must parse (leniently, see parseInt); the type must be
// optional, checked BEFORE the signature, so a correctly signed token for
// admin.manual_email is refused; only then is the HMAC recomputed over the
// parsed id and compared in constant time.
//
// Quirks kept on purpose (integrations.md Q9), because a stricter parser
// would reject links the old app accepted: the id is read like JavaScript's
// parseInt(x, 10) ("07", " 7", "7abc" all read as 7, and the signature is
// then checked over the canonical "7:<type>"), and the signature is decoded
// like Node's Buffer.from(x, "hex"), which stops at the first invalid
// character, so a valid signature followed by junk also verifies. No
// privilege is gained: the HMAC still covers the canonical id and type.
func (s Signer) Verify(token string) (Claims, error) {
	parts := strings.Split(token, ":")
	if len(parts) != 3 {
		return Claims{}, ErrInvalidToken
	}
	userID, ok := parseInt(parts[0])
	if !ok {
		return Claims{}, ErrInvalidToken
	}
	if !IsOptional(parts[1]) {
		return Claims{}, ErrInvalidToken
	}
	want, err := s.mac(strconv.FormatInt(userID, 10) + ":" + parts[1])
	if err != nil {
		return Claims{}, err
	}
	wantBytes, _ := hex.DecodeString(want)
	given := nodeHexDecode(parts[2])
	if len(given) != len(wantBytes) || !hmac.Equal(given, wantBytes) {
		return Claims{}, ErrInvalidToken
	}
	return Claims{UserID: userID, Type: Type(parts[1])}, nil
}

// parseInt is JavaScript's parseInt(s, 10) for the cases that matter: skip
// leading whitespace, an optional sign, then as many decimal digits as there
// are, ignoring whatever follows. No digits is NaN (false). A value that does
// not fit an int64 is also refused: JavaScript would have lost precision and
// no real id is near it.
func parseInt(s string) (int64, bool) {
	s = strings.TrimLeftFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == 0xFEFF })
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	n, err := strconv.ParseInt(s[:end], 10, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		n = -n
	}
	return n, true
}

// nodeHexDecode is Buffer.from(s, "hex"): whole pairs of hex digits are
// decoded until the first pair that is not (or the string runs out, dropping
// a final odd digit). Case does not matter.
func nodeHexDecode(s string) []byte {
	var out []byte
	for i := 0; i+1 < len(s); i += 2 {
		hi, ok1 := hexVal(s[i])
		lo, ok2 := hexVal(s[i+1])
		if !ok1 || !ok2 {
			break
		}
		out = append(out, hi<<4|lo)
	}
	return out
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// Links are the two URLs one token makes.
//
// They differ because their callers differ. Page is what a person clicks in
// the footer and it only ASKS (a visible link gets followed by scanners and
// prefetchers, so it must not act). Post is what a mail client's own
// unsubscribe button POSTs to (RFC 8058), and acting is exactly its job.
type Links struct {
	Page string
	Post string
}

// UnsubscribeLinks builds both links for one reader and one type:
// `<base>/unsubscribe?t=<token>` and `<base>/api/unsubscribe?t=<token>`, with
// the token percent-encoded like encodeURIComponent (so ":" becomes %3A). base
// is APP_BASE_URL as configured; nothing is trimmed, as in the old code.
func (s Signer) UnsubscribeLinks(base string, userID int64, t Type) (Links, error) {
	token, err := s.Sign(userID, t)
	if err != nil {
		return Links{}, err
	}
	enc := EncodeURIComponent(token)
	return Links{
		Page: base + "/unsubscribe?t=" + enc,
		Post: base + "/api/unsubscribe?t=" + enc,
	}, nil
}

// EncodeURIComponent is JavaScript's encodeURIComponent: everything but
// letters, digits and - _ . ! ~ * ' ( ) is percent-encoded, as UTF-8. Not
// url.QueryEscape, which differs (space, and the unreserved set).
func EncodeURIComponent(s string) string {
	const hexUpper = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexUpper[c>>4])
		b.WriteByte(hexUpper[c&15])
	}
	return b.String()
}
