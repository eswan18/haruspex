package ops

import (
	"context"

	"github.com/eswan18/haruspex/api/internal/store"
)

// Feature flags (E40 to E43, A/feature_flags.ts and C/featureEnabled). The
// table has no row-level security, so every operation here reads and writes
// on the bare pool with no transaction, as the old code used the bare db
// handle; the checks below are the only gate.

// FeatureEnabled reports whether a flag is on for the caller (E40,
// A/hasFeatureEnabled over C/featureEnabled, and the old GET
// /api/feature-flags/{name}). The caller's own row beats the default row
// (user_id NULL); a flag with no row is off. Any name is accepted.
//
// The old userId argument is gone: the flag is always evaluated for the
// caller (the effective user, so an impersonating admin sees the target's
// flags), which makes "someone else's id" unreachable. Anonymous callers are
// refused with the old message, "Unauthorized".
func (s *Service) FeatureEnabled(ctx context.Context, caller *Caller, name string) (bool, error) {
	const operation = "hasFeatureEnabled"
	id, ok := caller.UserID()
	if !ok {
		return false, Unauthorized("Unauthorized")
	}
	enabled, err := store.FeatureEnabled(ctx, s.pool, id, name)
	if err != nil {
		return false, s.failure(ctx, operation, "Failed to check feature flag", err)
	}
	return enabled, nil
}

// ListFeatureFlags returns every flag row with its user's name, email and
// admin bit, in no particular order (E41, A/getFeatureFlags). Site admins
// only; anonymous callers get the same refusal.
func (s *Service) ListFeatureFlags(ctx context.Context, caller *Caller) ([]VFeatureFlag, error) {
	const operation = "getFeatureFlags"
	if !caller.IsAdmin() {
		return nil, Unauthorized("Only admins can get all feature flags")
	}
	rows, err := store.ListFeatureFlags(ctx, s.pool)
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to retrieve feature flags", err)
	}
	out := make([]VFeatureFlag, 0, len(rows))
	for _, r := range rows {
		out = append(out, vFeatureFlagFromRow(r))
	}
	return out, nil
}

// CreateFeatureFlag inserts a flag row as given and returns its id (E42,
// A/createFeatureFlag). Site admins only. Nothing is validated: any name is
// accepted, and a second row for the same (name, user_id) or an unknown user
// id is refused by the database and comes back as the generic
// DATABASE_ERROR.
func (s *Service) CreateFeatureFlag(ctx context.Context, caller *Caller, in FeatureFlagCreate) (int64, error) {
	const operation = "createFeatureFlag"
	if !caller.IsAdmin() {
		return 0, Unauthorized("Only admins can create feature flags")
	}
	id, err := store.InsertFeatureFlag(ctx, s.pool, in.Name, in.UserID, in.Enabled)
	if err != nil {
		return 0, s.failure(ctx, operation, "Failed to create feature flag", err)
	}
	return id, nil
}

// UpdateFeatureFlag turns one flag row on or off (E43, A/updateFeatureFlag).
// Site admins only.
//
// TRAP, reproduced: the row count is not checked, so an id that does not
// exist is a success that changes nothing.
func (s *Service) UpdateFeatureFlag(ctx context.Context, caller *Caller, id int64, in FeatureFlagUpdate) error {
	const operation = "updateFeatureFlag"
	if !caller.IsAdmin() {
		return Unauthorized("Only admins can update feature flags")
	}
	if _, err := store.SetFeatureFlagEnabled(ctx, s.pool, id, in.Enabled); err != nil {
		return s.failure(ctx, operation, "Failed to update feature flag", err)
	}
	return nil
}
