package notify

import (
	"errors"
	"strings"
	"testing"
)

// Fixed vectors, derived independently of this package's code. The first
// three are in integrations.md section 5.1 and were produced by the old
// TypeScript's own algorithm,
//
//	crypto.createHmac("sha256", process.env.JWT_SECRET)
//	      .update(`${userId}:${type}`).digest("hex")
//
// and re-checked here with Python's hmac and Node's crypto on the literal
// strings. Worked by hand for the first row:
//
//	key  = "test-secret" (UTF-8 bytes)
//	data = "7:competition.prop_added"
//	hex(HMAC-SHA256(key, data)) =
//	  1ea0da0174fa49354dfb0678079b9de6b5b0a1bfdad1292637bb53b5a2b6fe82
//	token = data + ":" + that hex
//
// A reader can check any row with:
//
//	node -e 'console.log(require("crypto").createHmac("sha256","test-secret")
//	  .update("7:competition.prop_added").digest("hex"))'
var vectors = []struct {
	secret string
	userID int64
	typ    Type
	token  string
}{
	{"test-secret", 7, PropAdded, "7:competition.prop_added:1ea0da0174fa49354dfb0678079b9de6b5b0a1bfdad1292637bb53b5a2b6fe82"},
	{"test-secret", 7, Announcement, "7:admin.announcement:3f9adc92829dbe2e89a9c8beae43df609586f665525f99b5e42af797023722d7"},
	{"e2e", 1, MemberAdded, "1:competition.member_added:a5aeac5381186fd9290a98a449ec6085e4c78154bc72154a042a21db6e92ab26"},
}

func TestFixedVectors(t *testing.T) {
	for _, v := range vectors {
		s := NewSigner(v.secret)
		got, err := s.Sign(v.userID, v.typ)
		if err != nil || got != v.token {
			t.Errorf("Sign(%d, %s) = %q, %v; want %q", v.userID, v.typ, got, err, v.token)
		}
		claims, err := s.Verify(v.token)
		if err != nil || claims != (Claims{v.userID, v.typ}) {
			t.Errorf("Verify(%q) = %v, %v", v.token, claims, err)
		}
	}
}

func TestLinkVector(t *testing.T) {
	// integrations.md 5.1: first row as a link on base https://haruspex.fyi.
	links, err := NewSigner("test-secret").UnsubscribeLinks("https://haruspex.fyi", 7, PropAdded)
	if err != nil {
		t.Fatal(err)
	}
	const tok = "7%3Acompetition.prop_added%3A1ea0da0174fa49354dfb0678079b9de6b5b0a1bfdad1292637bb53b5a2b6fe82"
	if links.Page != "https://haruspex.fyi/unsubscribe?t="+tok {
		t.Errorf("page link = %q", links.Page)
	}
	if links.Post != "https://haruspex.fyi/api/unsubscribe?t="+tok {
		t.Errorf("post link = %q", links.Post)
	}
}

func TestRoundTripsTheReaderAndTheNotification(t *testing.T) {
	s := NewSigner(testSecret)
	tok, _ := s.Sign(7, PropAdded)
	c, err := s.Verify(tok)
	if err != nil || c.UserID != 7 || c.Type != PropAdded {
		t.Fatalf("Verify = %v, %v", c, err)
	}
}

func TestRefusesATokenSignedWithAnotherSecret(t *testing.T) {
	tok, _ := NewSigner(testSecret).Sign(7, PropAdded)
	// Rotating the secret is the only revocation these links have, since
	// they deliberately never expire.
	if _, err := NewSigner("rotated-secret").Verify(tok); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("err = %v, want ErrInvalidToken", err)
	}
}

func TestRefusesATamperedToken(t *testing.T) {
	s := NewSigner(testSecret)
	tok, _ := s.Sign(7, PropAdded)
	for name, forged := range map[string]string{
		"reader swapped":       strings.Replace(tok, "7:", "8:", 1),
		"notification swapped": strings.Replace(tok, "competition.prop_added", "competition.member_added", 1),
		"signature flipped":    tok[:len(tok)-1] + "0",
		"signature truncated":  tok[:len(tok)-2],
	} {
		if _, err := s.Verify(forged); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
		}
	}
}

func TestRefusesMailThatCannotBeTurnedOffHoweverWellSigned(t *testing.T) {
	s := NewSigner(testSecret)
	// Nothing should mint one of these, but a token is only as good as what
	// the reader of it will act on. The vector is HMAC("7:admin.manual_email").
	tok, _ := s.Sign(7, ManualEmail)
	if tok != "7:admin.manual_email:a5ea43aa0fc8da635bbf9719553c0f3f3f2865995952e031ecafdfdce6161bb0" {
		t.Fatalf("signing vector changed: %q", tok)
	}
	if _, err := s.Verify(tok); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("err = %v, want ErrInvalidToken", err)
	}
	if _, err := s.Sign(7, "competition.prop_removed"); err != nil {
		t.Fatal(err)
	}
}

func TestRefusesRubbish(t *testing.T) {
	s := NewSigner(testSecret)
	for _, tok := range []string{
		"",
		"not-a-token",
		"7:competition.prop_added",
		"7:competition.prop_added:",
		"7:competition.prop_added:zz",
		":::",
		"seven:competition.prop_added:abcd",
		"7:competition.prop_added:deadbeef",
		"7:competition.prop_added:a:b",
	} {
		if _, err := s.Verify(tok); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("Verify(%q) err = %v, want ErrInvalidToken", tok, err)
		}
	}
}

// The check order: type optionality comes before the signature, so with no
// secret a token for a non-optional type is still just invalid, while one
// that reaches the HMAC reports the missing secret.
func TestOrderOfChecks(t *testing.T) {
	s := NewSigner("")
	if _, err := s.Verify("7:admin.manual_email:abcd"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("non-optional type with no secret: err = %v, want ErrInvalidToken", err)
	}
	if _, err := s.Verify("x:competition.prop_added:abcd"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("bad id with no secret: err = %v, want ErrInvalidToken", err)
	}
	if _, err := s.Verify("7:competition.prop_added:abcd"); !errors.Is(err, ErrNoSecret) {
		t.Errorf("reaching the HMAC with no secret: err = %v, want ErrNoSecret", err)
	}
}

func TestRefusesToSignWithoutASecret(t *testing.T) {
	// Rather than signing with nothing.
	if _, err := NewSigner("").Sign(7, PropAdded); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("err = %v, want ErrNoSecret", err)
	}
	if _, err := NewSigner("").UnsubscribeLinks(testBase, 7, PropAdded); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("links err = %v, want ErrNoSecret", err)
	}
}

// Q9: the old verifier was lenient and links in old mail may rely on it.
func TestLenientParsingQ9(t *testing.T) {
	s := NewSigner("test-secret")
	const sig = "1ea0da0174fa49354dfb0678079b9de6b5b0a1bfdad1292637bb53b5a2b6fe82"
	for _, tok := range []string{
		"07:competition.prop_added:" + sig,
		" 7:competition.prop_added:" + sig,
		"7abc:competition.prop_added:" + sig,
		"+7:competition.prop_added:" + sig,
		"7:competition.prop_added:" + strings.ToUpper(sig),
		"7:competition.prop_added:" + sig + "zz", // stops at the first non-hex pair
		"7:competition.prop_added:" + sig + "f",  // dangling odd digit dropped
	} {
		c, err := s.Verify(tok)
		if err != nil || c.UserID != 7 || c.Type != PropAdded {
			t.Errorf("Verify(%q) = %v, %v; the old verifier accepted it", tok, c, err)
		}
	}
}

func TestEncodeURIComponent(t *testing.T) {
	// Values from Node's encodeURIComponent.
	for in, want := range map[string]string{
		"7:competition.prop_added:abc": "7%3Acompetition.prop_added%3Aabc",
		"a b&c=d/e?f":                  "a%20b%26c%3Dd%2Fe%3Ff",
		"-_.!~*'()":                    "-_.!~*'()",
		"é+":                           "%C3%A9%2B",
	} {
		if got := EncodeURIComponent(in); got != want {
			t.Errorf("EncodeURIComponent(%q) = %q, want %q", in, got, want)
		}
	}
}
