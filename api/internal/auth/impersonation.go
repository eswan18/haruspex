package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// impersonationLifetime is both the cookie's Max-Age and the server-side
// limit on the timestamp inside it.
const impersonationLifetime = time.Hour

// errNoJWTSecret is the old "JWT_SECRET is not set": impersonation cannot be
// started without the key.
var errNoJWTSecret = errors.New("JWT_SECRET is not set")

// impersonation is a verified impersonate cookie: admin AdminID is acting as
// user UserID.
type impersonation struct {
	UserID  int64
	AdminID int64
}

// signImpersonation builds the cookie value
// "{userId}:{adminId}:{timestampMs}:{hex hmac}" (lib/auth/impersonation.ts).
// Despite the secret's name it is not a JWT: the signature is
// HMAC-SHA256, keyed by JWT_SECRET, over the first three fields joined by
// colons.
func signImpersonation(secret string, userID, adminID int64, now time.Time) (string, error) {
	if secret == "" {
		return "", errNoJWTSecret
	}
	data := fmt.Sprintf("%d:%d:%d", userID, adminID, now.UnixMilli())
	return data + ":" + hex.EncodeToString(impersonationMAC(secret, data)), nil
}

// verifyImpersonation checks a cookie value and returns what it says, or
// false: no secret, not four fields, a field that is not an integer, older
// than an hour, or a signature that does not match.
//
// One difference from the original, which read the numbers with JavaScript's
// parseInt and so tolerated trailing junk ("12abc" read as 12) before
// re-signing the parsed values. Here each field must be a plain decimal
// integer. A cookie this app issued always is.
func verifyImpersonation(secret, token string, now time.Time) (impersonation, bool) {
	if secret == "" {
		return impersonation{}, false
	}
	parts := strings.Split(token, ":")
	if len(parts) != 4 {
		return impersonation{}, false
	}
	userID, err1 := strconv.ParseInt(parts[0], 10, 64)
	adminID, err2 := strconv.ParseInt(parts[1], 10, 64)
	timestamp, err3 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return impersonation{}, false
	}
	// Only age is limited; a timestamp in the future passes, as it did.
	if now.UnixMilli()-timestamp > impersonationLifetime.Milliseconds() {
		return impersonation{}, false
	}
	given, err := hex.DecodeString(parts[3])
	if err != nil {
		return impersonation{}, false
	}
	want := impersonationMAC(secret, fmt.Sprintf("%d:%d:%d", userID, adminID, timestamp))
	if !hmac.Equal(given, want) { // constant-time, and false on a length mismatch
		return impersonation{}, false
	}
	return impersonation{UserID: userID, AdminID: adminID}, true
}

func impersonationMAC(secret, data string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(data))
	return mac.Sum(nil)
}
