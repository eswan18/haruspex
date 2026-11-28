package ops

import (
	"context"

	"github.com/eswan18/haruspex/api/internal/notify"
)

// Notification preferences (E44, E45, A/notification-preferences.ts). The
// rules (the registry, its defaults, "a row exists only where the reader
// chose") are notify's, through *notify.Preferences, so the account page,
// the unsubscribe link and the mail itself cannot disagree.

// GetNotificationPreferences returns the caller's effective preference for
// every optional notification type (E44, A/getNotificationPreferences): the
// stored choice where they made one, the registry default otherwise.
//
// The old code read as the caller (withRLS); notify reads on the bare pool.
// The table's SELECT policy is USING (true), so the rows are the same.
func (s *Service) GetNotificationPreferences(ctx context.Context, caller *Caller) (*NotificationPreferences, error) {
	const operation = "getNotificationPreferences"
	id, ok := caller.UserID()
	if !ok {
		return nil, Unauthorized("You must be signed in to read your notification settings")
	}
	effective, err := s.prefs.Effective(ctx, id)
	if err != nil {
		return nil, s.failure(ctx, operation, "Failed to read your notification settings", err)
	}
	out := notificationPreferencesFrom(effective)
	return &out, nil
}

// SetNotificationPreference records the caller's choice for one type (E45,
// A/setNotificationPreference): an upsert, written as the caller, stored even
// when it equals the default (that is what keeps the reader where they put
// themselves if a default later changes).
//
// notificationType is the raw string from the path. Anything that is not an
// optional type (admin.manual_email, or a type nobody knows) is refused before
// any write, with the old message.
func (s *Service) SetNotificationPreference(ctx context.Context, caller *Caller, notificationType string, in NotificationPreferenceUpdate) error {
	const operation = "setNotificationPreference"
	id, ok := caller.UserID()
	if !ok {
		return Unauthorized("You must be signed in to change your notification settings")
	}
	if !notify.IsOptional(notificationType) {
		s.log.WarnContext(ctx, "Rejected a preference for a non-optional notification",
			"operation", operation, "userId", id, "type", notificationType)
		return Validation("That notification cannot be turned off")
	}
	if err := s.prefs.Set(ctx, id, notify.Type(notificationType), in.Enabled); err != nil {
		return s.failure(ctx, operation, "Failed to save your notification setting", err)
	}
	return nil
}
