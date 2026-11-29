// Package notify is everything haruspex does about email, which is to say
// everything except sending it: haruspex publishes one JSON event per
// recipient to Pub/Sub and the comms service renders and sends the mail.
//
// This file is the registry (what can be sent, and what a reader may turn
// off). preferences.go decides whether a reader wants a given mail,
// publish.go is the Pub/Sub side, events.go builds the four events,
// unsubscribe.go signs and verifies the links in the mail's footer, and
// handlers.go serves the two HTTP endpoints those links lead to.
//
// The package must not import ops or httpx: ops imports this package.
package notify

// Type is an event_type published to Pub/Sub, and equally the
// notification_type stored in notification_preferences. comms picks the email
// template by it, so the strings are an interface with another service and
// must never change.
type Type string

// The four things haruspex can cause to be mailed.
const (
	// MemberAdded: someone added you to a private competition.
	MemberAdded Type = "competition.member_added"
	// PropAdded: a prop was added to a private competition you are in.
	PropAdded Type = "competition.prop_added"
	// Announcement: an admin writing to every active user at once.
	Announcement Type = "admin.announcement"
	// ManualEmail: one admin writing to one person. Always delivered.
	ManualEmail Type = "admin.manual_email"
)

// Spec says what the registry knows about one Type.
type Spec struct {
	Type Type
	// Optional is true when a reader may turn the mail off, which is also
	// what puts it on the account page and gives it unsubscribe links.
	Optional bool
	// Default is what a reader who has never chosen gets. Meaningful only
	// when Optional.
	Default bool
	// Label and Description are what the account page and the unsubscribe
	// page show. Empty when not Optional.
	Label       string
	Description string
}

// registry is in the old registry's order, which the account page and the
// admin stats page list in.
//
// A reader's row in notification_preferences is written only when they
// choose, so everyone who never chose follows the Default here. Changing a
// default therefore moves them, silently: registry_test.go pins the values
// and says what to do first (a migration that writes the OLD value as an
// explicit row for every user without one).
var registry = []Spec{
	{
		Type: MemberAdded, Optional: true, Default: true,
		Label:       "Added to a competition",
		Description: "When someone adds you to a private competition.",
	},
	{
		Type: PropAdded, Optional: true, Default: true,
		Label:       "New props",
		Description: "When a prop is added to an open competition of yours.",
	},
	// An admin writing to everyone, unlike the one-to-one message, so a
	// reader may turn it off.
	{
		Type: Announcement, Optional: true, Default: true,
		Label:       "Announcements",
		Description: "Occasional messages to everyone on Haruspex, like the yearly call for prop ideas.",
	},
	// One person writing to another. Muting it would silently eat a message
	// meant for this reader alone, so it cannot be muted, and nothing may
	// filter on it.
	{Type: ManualEmail, Optional: false},
}

// Registry returns every known type in registry order. The slice is a copy.
func Registry() []Spec {
	out := make([]Spec, len(registry))
	copy(out, registry)
	return out
}

// Lookup returns the spec for a type string, or false if it is not known.
func Lookup(t string) (Spec, bool) {
	for _, s := range registry {
		if string(s.Type) == t {
			return s, true
		}
	}
	return Spec{}, false
}

// IsOptional reports whether t is known and a reader may turn it off. It is
// the old isOptionalNotification: false for admin.manual_email and for
// anything it does not know.
func IsOptional(t string) bool {
	s, ok := Lookup(t)
	return ok && s.Optional
}

// OptionalTypes returns the types a reader may turn off, in registry order:
// the only types a preference can name.
func OptionalTypes() []Type {
	var out []Type
	for _, s := range registry {
		if s.Optional {
			out = append(out, s.Type)
		}
	}
	return out
}

// DefaultFor is what a reader who has never chosen gets. Like the old
// notificationDefault it answers true for a type that is not optional (such
// mail is always sent) and for one it does not know; callers that care about
// the difference check IsOptional first.
func DefaultFor(t Type) bool {
	s, ok := Lookup(string(t))
	if !ok || !s.Optional {
		return true
	}
	return s.Default
}
