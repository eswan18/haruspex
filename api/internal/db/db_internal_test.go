package db

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// What Open's pool does with a connection string.
const (
	tlsOff        = "off"        // plaintext, and nothing else
	tlsVerified   = "verified"   // TLS only; the certificate checked against the system's roots and the host name
	tlsUnverified = "unverified" // TLS without both checks, or with a plaintext fallback
)

// tlsOutcome classifies every connection attempt the pool Open builds from
// connString would make.
func tlsOutcome(t *testing.T, connString string) string {
	t.Helper()
	pc, err := parseConfig(connString)
	if err != nil {
		t.Fatalf("parseConfig(%q): %v", connString, err)
	}
	cfg := pc.ConnConfig.Config
	attempts := append([]*pgconn.FallbackConfig{{Host: cfg.Host, Port: cfg.Port, TLSConfig: cfg.TLSConfig}}, cfg.Fallbacks...)
	plaintext, verified := 0, 0
	for _, a := range attempts {
		switch c := a.TLSConfig; {
		case c == nil:
			plaintext++
		case !c.InsecureSkipVerify && c.VerifyPeerCertificate == nil && c.RootCAs == nil && c.ServerName == a.Host:
			verified++
		}
	}
	switch {
	case plaintext == len(attempts):
		return tlsOff
	case verified == len(attempts):
		return tlsVerified
	default:
		return tlsUnverified
	}
}

func TestTLSRule(t *testing.T) {
	cases := []struct{ name, in, want string }{
		// Loopback hosts get no TLS: a developer's database, a test container.
		{"localhost", "postgres://u:p@localhost:5432/db", tlsOff},
		{"localhost in capitals, other parameters", "postgresql://u:p@LocalHost/db?application_name=x", tlsOff},
		{"IPv4 loopback", "postgres://u:p@127.0.0.1:5432/db", tlsOff},
		{"IPv6 loopback", "postgres://u:p@[::1]:5432/db", tlsOff},
		{"every host of several is local", "postgres://u:p@localhost:5432,127.0.0.1:5433/db", tlsOff},
		{"keyword/value, localhost", "host=localhost user=u dbname=d", tlsOff},
		{"keyword/value, IPv6 loopback", "host=::1 user=u dbname=d", tlsOff},

		// Anything else is verified.
		{"Neon's direct host", "postgres://u:p@ep-quiet-sky-123456.us-east-2.aws.neon.tech/neondb", tlsVerified},
		{"Neon's pooled host", "postgres://u:p@ep-quiet-sky-123456-pooler.us-east-2.aws.neon.tech/neondb?application_name=x", tlsVerified},
		{"an empty query", "postgres://u:p@db.example.com/db?", tlsVerified},
		{"keyword/value, remote", "host=db.example.com user=u dbname=d", tlsVerified},

		// The traps of a substring test: "localhost" anywhere but the host.
		{"password is localhost", "postgres://u:localhost@db.example.com/db", tlsVerified},
		{"user is localhost", "postgres://localhost:p@db.example.com/db", tlsVerified},
		{"database is localhost", "postgres://u:p@db.example.com/localhost", tlsVerified},
		{"a parameter says localhost", "postgres://u:p@db.example.com/db?application_name=localhost", tlsVerified},
		{"host begins with localhost", "postgres://u:p@localhost.evil.example/db", tlsVerified},
		{"host ends with localhost", "postgres://u:p@notlocalhost/db", tlsVerified},
		{"keyword/value, password is localhost", "host=db.example.com user=u password=localhost dbname=d", tlsVerified},
		// pgx connects to ?host=, not to the URL's host.
		{"host parameter overrides a local URL host", "postgres://u:p@localhost/db?host=db.example.com", tlsVerified},
		{"one host of several is remote", "postgres://u:p@localhost:5432,db.example.com:5432/db", tlsVerified},

		// Nor is a mention of sslmode an sslmode. pgx ends the password at
		// the first '@', so a '?' or '#' before it is part of the password.
		{"password mentions sslmode", "postgres://u:sslmode=disable@db.example.com/db", tlsVerified},
		{"password holds a query", "postgres://u:x?sslmode=disable@db.example.com/db", tlsVerified},
		{"password holds a '#'", "postgres://u:x#y@db.example.com/db", tlsVerified},
		{"database name holds a '#'", "postgres://u:p@db.example.com/db#localhost", tlsVerified},
		{"keyword/value, password mentions sslmode", "host=db.example.com password=sslmode user=u", tlsVerified},

		// An sslmode the string names is taken at its word.
		{"explicit disable on a remote host", "postgres://u:p@db.example.com/db?sslmode=disable", tlsOff},
		{"explicit disable, key percent-encoded", "postgres://u:p@db.example.com/db?%73slmode=disable", tlsOff},
		{"explicit verify-full on loopback", "postgres://u:p@127.0.0.1/db?sslmode=verify-full", tlsVerified},
		{"explicit require: TLS, unverified", "postgres://u:p@ep-x.neon.tech/neondb?sslmode=require", tlsUnverified},
		{"ssl=true, pgx's alias for require", "postgres://u:p@ep-x.neon.tech/neondb?ssl=true", tlsUnverified},
		{"keyword/value, explicit disable", "host=db.example.com sslmode=disable user=u", tlsOff},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := tlsOutcome(t, c.in); got != c.want {
				withMode, _ := withSSLMode(c.in)
				t.Errorf("%s: TLS %s, want %s (withSSLMode gave %q)", c.in, got, c.want, withMode)
			}
		})
	}
}

func TestWithSSLModeText(t *testing.T) {
	cases := []struct{ in, want, mode string }{
		{"postgres://u:p@localhost:5432/db", "postgres://u:p@localhost:5432/db?sslmode=disable", "disable"},
		{"postgres://u:p@db.example.com/db?x=1", "postgres://u:p@db.example.com/db?x=1&sslmode=verify-full", "verify-full"},
		{"postgres://u:p@db.example.com/db?x=1&", "postgres://u:p@db.example.com/db?x=1&sslmode=verify-full", "verify-full"},
		{"postgres://u:x?y@db.example.com/db", "postgres://u:x?y@db.example.com/db?sslmode=verify-full", "verify-full"},
		{"postgres://u:p@db.example.com/db?sslmode=require", "postgres://u:p@db.example.com/db?sslmode=require", ""},
		{"host=db.example user=u", "sslmode=verify-full host=db.example user=u", "verify-full"},
		{"host=db.example sslmode=disable", "sslmode=verify-full host=db.example sslmode=disable", ""},
		// Unparseable: never local. pgx then refuses it (see below).
		{"postgres://u:p@localhost:notaport/db", "postgres://u:p@localhost:notaport/db?sslmode=verify-full", "verify-full"},
		{"postgres://u:p@localhost/db%zz", "postgres://u:p@localhost/db%zz?sslmode=verify-full", "verify-full"},
	}
	for _, c := range cases {
		if got, mode := withSSLMode(c.in); got != c.want || mode != c.mode {
			t.Errorf("withSSLMode(%q)\n got %q, %q\nwant %q, %q", c.in, got, mode, c.want, c.mode)
		}
	}
}

func TestOpenRejectsBadURLsWithoutEchoingThem(t *testing.T) {
	if _, err := Open(context.Background(), ""); err == nil {
		t.Error("empty URL should fail")
	}
	for _, url := range []string{
		"postgres://u:hunter2@host:notaport/db",
		"postgres://u:hunter2@localhost/notaport%zz",
	} {
		_, err := Open(context.Background(), url)
		if err == nil {
			t.Fatalf("malformed URL should fail: %s", url)
		}
		if got := err.Error(); containsAny(got, "hunter2", "notaport") {
			t.Errorf("error echoes the connection string: %s", got)
		}
	}
}

func TestUsesSSLModeRefusesWhatTheRuleDidNotAskFor(t *testing.T) {
	// The check parseConfig makes after parsing, so that a string pgx reads
	// differently from withSSLMode fails instead of connecting unverified.
	parse := func(s string) *pgconn.Config {
		t.Helper()
		cfg, err := pgconn.ParseConfig(s)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	if usesSSLMode(parse("postgres://u:p@db.example.com/db?sslmode=require"), "verify-full") {
		t.Error("require is not verify-full")
	}
	if usesSSLMode(parse("postgres://u:p@db.example.com/db?sslmode=prefer"), "verify-full") {
		t.Error("prefer (pgx's default) is not verify-full")
	}
	if usesSSLMode(parse("postgres://u:p@localhost/db?sslmode=prefer"), "disable") {
		t.Error("prefer is not disable")
	}
	if !usesSSLMode(parse("postgres://u:p@db.example.com/db?sslmode=verify-full"), "verify-full") {
		t.Error("verify-full is verify-full")
	}
	if !usesSSLMode(parse("postgres://u:p@localhost/db?sslmode=disable"), "disable") {
		t.Error("disable is disable")
	}
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if len(sub) > 0 && len(s) >= len(sub) {
			for i := 0; i+len(sub) <= len(s); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
		}
	}
	return false
}

func TestActorSettingValue(t *testing.T) {
	if v := Nobody.settingValue(); v != nil {
		t.Errorf("nobody must bind SQL NULL, got %q", *v)
	}
	if v := User(42).settingValue(); v == nil || *v != "42" {
		t.Errorf("user 42 must bind the text 42, got %v", v)
	}
	if _, ok := Nobody.ID(); ok {
		t.Error("Nobody has no id")
	}
	if id, ok := User(0).ID(); !ok || id != 0 {
		t.Error("User(0) is a user, not Nobody")
	}
}

func TestAsViolationClassifiesSQLSTATEs(t *testing.T) {
	cases := []struct {
		code string
		kind ViolationKind
		ok   bool
	}{
		{"23505", UniqueViolation, true},
		{"23503", ForeignKeyViolation, true},
		{"23514", CheckViolation, true},
		{"42501", RLSRefusal, true},
		{"P0001", TriggerException, true},
		{"23502", 0, false}, // not-null: not distinguished
		{"40001", 0, false},
	}
	for _, c := range cases {
		pgErr := &pgconn.PgError{Code: c.code, ConstraintName: "some_constraint", Message: "msg", TableName: "props"}
		wrapped := fmt.Errorf("committing transaction: %w", pgErr)
		v, ok := AsViolation(wrapped)
		if ok != c.ok || v.Kind != c.kind {
			t.Errorf("%s: got kind %d ok %v, want %d %v", c.code, v.Kind, ok, c.kind, c.ok)
		}
		if ok && (v.Constraint != "some_constraint" || v.Message != "msg" || v.Table != "props") {
			t.Errorf("%s: details lost: %+v", c.code, v)
		}
	}
	if _, ok := AsViolation(nil); ok {
		t.Error("nil is not a violation")
	}
	if _, ok := AsViolation(errors.New("plain")); ok {
		t.Error("a non-Postgres error is not a violation")
	}
}
