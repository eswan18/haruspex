package ops

import "github.com/eswan18/haruspex/api/internal/store"

func init() {
	registerTypes("3.10 Feature flags", VFeatureFlag{}, FeatureFlagCreate{}, FeatureFlagUpdate{})
}

// VFeatureFlag is a v_feature_flags row (E41).
type VFeatureFlag struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// UserID is null for the default row for everyone.
	UserID      *int64  `json:"user_id"`
	Enabled     bool    `json:"enabled"`
	UserName    *string `json:"user_name"`
	UserEmail   *string `json:"user_email"`
	UserIsAdmin *bool   `json:"user_is_admin"`
}

// FeatureFlagCreate is E42's body, inserted as given. UserID is the flag's
// subject (absent or null: the default row), not an owner field.
type FeatureFlagCreate struct {
	Name    string `json:"name"`
	UserID  *int64 `json:"user_id,omitempty"`
	Enabled bool   `json:"enabled"`
}

// FeatureFlagUpdate is E43's body.
type FeatureFlagUpdate struct {
	Enabled bool `json:"enabled"`
}

func vFeatureFlagFromRow(r store.VFeatureFlag) VFeatureFlag {
	return VFeatureFlag{
		ID: r.ID, Name: r.Name, UserID: r.UserID, Enabled: r.Enabled,
		UserName: r.UserName, UserEmail: r.UserEmail, UserIsAdmin: r.UserIsAdmin,
	}
}
