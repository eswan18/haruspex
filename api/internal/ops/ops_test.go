package ops

import (
	"errors"
	"strings"
	"testing"
)

func TestErrorConstructorsAndCodes(t *testing.T) {
	cases := []struct {
		err  *Error
		code string
	}{
		{Unauthorized("m"), "UNAUTHORIZED"},
		{NotFound("m"), "NOT_FOUND"},
		{Validation("m"), "VALIDATION_ERROR"},
		{ValidationFields("m", map[string][]string{"name": {"Required"}}), "VALIDATION_ERROR"},
		{Database("m"), "DATABASE_ERROR"},
		{Unknown("m"), "UNKNOWN_ERROR"},
	}
	for _, c := range cases {
		if string(c.err.Code) != c.code || c.err.Message != "m" {
			t.Errorf("got %q/%q, want %q/m", c.err.Code, c.err.Message, c.code)
		}
	}
	if got := ValidationFields("m", map[string][]string{"name": {"Required"}}).Fields["name"][0]; got != "Required" {
		t.Errorf("fields not carried: %q", got)
	}
}

func TestErrorCauseIsKeptButSeparate(t *testing.T) {
	cause := errors.New("duplicate key value (secret@example.com)")
	base := Database("Failed to create prop")
	err := base.WithCause(cause)

	if !errors.Is(err, cause) {
		t.Fatal("cause not reachable through errors.Is")
	}
	if base.Unwrap() != nil {
		t.Fatal("WithCause must not modify the receiver")
	}
	if err.Message != "Failed to create prop" {
		t.Fatalf("message changed: %q", err.Message)
	}
	if !strings.Contains(err.Error(), "duplicate key") {
		t.Fatalf("Error() should include the cause for logs: %q", err.Error())
	}
	var target *Error
	if !errors.As(error(err), &target) || target.Code != CodeDatabase {
		t.Fatal("errors.As did not find *Error")
	}
}

func TestNilAndZeroCallerAreAnonymous(t *testing.T) {
	var nilCaller *Caller
	for name, c := range map[string]*Caller{"nil": nilCaller, "zero": {}} {
		if !c.Anonymous() {
			t.Errorf("%s: want anonymous", name)
		}
		if _, ok := c.UserID(); ok {
			t.Errorf("%s: want no user id", name)
		}
		if c.IsAdmin() || c.Impersonated() {
			t.Errorf("%s: want neither admin nor impersonated", name)
		}
		if _, ok := c.RealUser(); ok {
			t.Errorf("%s: want no real user", name)
		}
		if c.EffectiveView() != ViewRLS {
			t.Errorf("%s: want rls view", name)
		}
		if !c.HasScope(ScopeWrite) {
			t.Errorf("%s: scopes only limit bearer callers", name)
		}
	}
}

func TestCallerImpersonationAndScopes(t *testing.T) {
	admin := User{ID: 1, IsAdmin: true}
	c := &Caller{User: User{ID: 7}, Impersonator: &admin}
	if id, ok := c.UserID(); !ok || id != 7 {
		t.Fatalf("effective id = %d, %v", id, ok)
	}
	if c.IsAdmin() {
		t.Fatal("impersonating an ordinary user must not be admin")
	}
	if real, _ := c.RealUser(); real.ID != 1 {
		t.Fatalf("real user = %d, want 1", real.ID)
	}

	bearer := &Caller{User: User{ID: 7}, Bearer: true, View: ViewMember, Scopes: []string{ScopeRead}}
	if !bearer.HasScope(ScopeRead) || bearer.HasScope(ScopeWrite) {
		t.Fatal("read-only token must have read and not write")
	}
	if bearer.EffectiveView() != ViewMember {
		t.Fatal("want member view")
	}
}
