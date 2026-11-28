package ops

import "github.com/eswan18/haruspex/api/internal/notify"

func init() {
	registerTypes("3.11 Notification preferences", NotificationPreferences{}, NotificationPreferenceUpdate{})
}

// NotificationPreferences is E44's result: for each optional notification
// type, the reader's stored choice or the registry default. Exactly these
// three members; the names are the type strings themselves, dots included.
//
// It is a struct and not a map so the member set is fixed in the type. (The
// generator must quote these names in TypeScript; see
// docs/rewrite/notes/types-diff.md.)
type NotificationPreferences struct {
	MemberAdded  bool `json:"competition.member_added"`
	PropAdded    bool `json:"competition.prop_added"`
	Announcement bool `json:"admin.announcement"`
}

// NotificationPreferenceUpdate is E45's body.
type NotificationPreferenceUpdate struct {
	Enabled bool `json:"enabled"`
}

// notificationPreferencesFrom fills the three members from notify's map. A
// type missing from the map cannot happen (Effective answers every optional
// type); it would read false.
func notificationPreferencesFrom(m map[notify.Type]bool) NotificationPreferences {
	return NotificationPreferences{
		MemberAdded:  m[notify.MemberAdded],
		PropAdded:    m[notify.PropAdded],
		Announcement: m[notify.Announcement],
	}
}
