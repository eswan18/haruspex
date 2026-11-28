package rules

import "testing"

// Ported from lib/prop-write-access.test.ts, describe("canCreateProps").
func TestCanCreateProps(t *testing.T) {
	tests := []struct {
		name        string
		isPrivate   bool
		role        CompetitionRole
		isSiteAdmin bool
		want        bool
	}{
		{"a private competition: lets its own admin write", true, RoleAdmin, false, true},
		{"a private competition: keeps a forecaster out", true, RoleForecaster, false, false},
		{"a private competition: keeps a non-member out", true, RoleNone, false, false},
		{"a private competition: keeps out a site admin who is not a member", true, RoleNone, true, false},
		{"a public competition: lets a site admin write", false, RoleNone, true, true},
		{"a public competition: keeps an ordinary forecaster out", false, RoleNone, false, false},
		{"a public competition: ignores the membership role entirely", false, RoleAdmin, false, false},
		// Not in the old suite.
		{"a private competition: a site admin who is only a forecaster stays out", true, RoleForecaster, true, false},
		{"a private competition: a site admin who is its admin may write", true, RoleAdmin, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CanCreateProps(tt.isPrivate, tt.role, tt.isSiteAdmin); got != tt.want {
				t.Errorf("CanCreateProps = %v, want %v", got, tt.want)
			}
		})
	}
}

// Ported from describe("canResolveProp").
func TestCanResolveProp(t *testing.T) {
	const me = int64(7)
	tests := []struct {
		name        string
		ownerID     *int64
		role        CompetitionRole
		isSiteAdmin bool
		want        bool
	}{
		{"lets the owner of a personal prop resolve it", ptr(me), RoleNone, false, true},
		{"keeps out anyone else from a personal prop", ptr(int64(8)), RoleNone, false, false},
		{"lets a competition admin resolve the competition's props", nil, RoleAdmin, false, true},
		{"keeps a forecaster out", nil, RoleForecaster, false, false},
		{"keeps out a reader of a public season, who has no role", nil, RoleNone, false, false},
		{"lets a site admin resolve anything", nil, RoleNone, true, true},
		// Not in the old suite.
		{"lets a site admin resolve someone else's personal prop", ptr(int64(8)), RoleNone, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CanResolveProp(me, tt.ownerID, tt.role, tt.isSiteAdmin); got != tt.want {
				t.Errorf("CanResolveProp = %v, want %v", got, tt.want)
			}
		})
	}
}
