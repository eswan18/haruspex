package db

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestWithSSLMode(t *testing.T) {
	cases := []struct{ in, want string }{
		// The old rule: the substring "localhost" turns TLS off...
		{"postgres://u:p@localhost:5432/db", "postgres://u:p@localhost:5432/db?sslmode=disable"},
		{"postgresql://u:p@localhost/db?application_name=x", "postgresql://u:p@localhost/db?application_name=x&sslmode=disable"},
		// ...anything else gets TLS without verification, 127.0.0.1 included.
		{"postgres://u:p@127.0.0.1:5432/db", "postgres://u:p@127.0.0.1:5432/db?sslmode=require"},
		{"postgres://u:p@ep-x.neon.tech/neondb", "postgres://u:p@ep-x.neon.tech/neondb?sslmode=require"},
		// A URL that chooses for itself is left alone.
		{"postgres://u:p@127.0.0.1/db?sslmode=disable", "postgres://u:p@127.0.0.1/db?sslmode=disable"},
		{"postgres://u:p@ep-x.neon.tech/neondb?sslmode=verify-full", "postgres://u:p@ep-x.neon.tech/neondb?sslmode=verify-full"},
		{"host=db.example user=u dbname=d", "host=db.example user=u dbname=d sslmode=require"},
	}
	for _, c := range cases {
		if got := withSSLMode(c.in); got != c.want {
			t.Errorf("withSSLMode(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestOpenRejectsBadURLsWithoutEchoingThem(t *testing.T) {
	if _, err := Open(context.Background(), ""); err == nil {
		t.Error("empty URL should fail")
	}
	_, err := Open(context.Background(), "postgres://u:hunter2@host:notaport/db")
	if err == nil {
		t.Fatal("malformed URL should fail")
	}
	if got := err.Error(); containsAny(got, "hunter2", "notaport") {
		t.Errorf("error echoes the connection string: %s", got)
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
