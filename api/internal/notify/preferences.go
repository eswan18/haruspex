package notify

import (
	"context"
	"errors"
	"fmt"
)

// ErrNotOptional is returned when a preference is read or written for a type
// a reader cannot turn off (admin.manual_email, or a type nobody knows).
var ErrNotOptional = errors.New("that notification cannot be turned off")

// Recipient is a person an event can go to, with the id the unsubscribe token
// needs. The id never reaches the event: comms is given an address, not a
// user.
type Recipient struct {
	ID    int64
	Email string
	Name  string
}

// PreferenceStore is the database access preferences need. The pgx
// implementation is PGStore (pgstore.go); MemStore (memstore.go) is the
// in-memory one the tests use.
//
// "A row exists only where the reader chose": the store reports only rows
// that exist. Applying the registry default for the rest is Preferences' job,
// so it happens in one place.
type PreferenceStore interface {
	// Chosen returns, for each of userIDs that has a stored choice for t,
	// that choice. Users with no row are absent from the map.
	Chosen(ctx context.Context, userIDs []int64, t Type) (map[int64]bool, error)
	// UserChoices returns every stored choice of one reader.
	UserChoices(ctx context.Context, userID int64) (map[Type]bool, error)
	// SetPreference upserts the reader's choice for t, whether or not it
	// equals the default (a choice is stored because it was made, which is
	// what stops a later default change moving them). Implementations write
	// as that reader so the row passes its own write policy.
	SetPreference(ctx context.Context, userID int64, t Type, enabled bool) error
}

// AudienceStore holds the recipient-selection queries. Each returns people
// already filtered by the registry default and their own opt-out, so the
// pgx implementation can do it in one query as the old code did.
type AudienceStore interface {
	// PropAddedAudience is everyone in the competition (admins included) bar
	// the author, who is active and has not turned competition.prop_added
	// off, ordered by user id. Read as the author, under row-level security.
	// Unlike the announcement audience it does NOT drop empty addresses (a
	// quirk of the old code, Q13).
	PropAddedAudience(ctx context.Context, authorID, competitionID int64) ([]Recipient, error)
	// AnnouncementAudience is every active user with a non-empty address who
	// has not turned admin.announcement off, the sender included, ordered by
	// user id. Read as the admin.
	AnnouncementAudience(ctx context.Context, adminID int64) ([]Recipient, error)
	// AnnouncementAudienceSize is how many people AnnouncementAudience would
	// return, for the confirmation the admin sees before sending.
	AnnouncementAudienceSize(ctx context.Context, adminID int64) (int, error)
}

// Store is everything the package reads from or writes to the database.
type Store interface {
	PreferenceStore
	AudienceStore
}

// Preferences answers "does this reader want this mail?".
type Preferences struct {
	store PreferenceStore
}

// NewPreferences returns Preferences over a store.
func NewPreferences(store PreferenceStore) *Preferences {
	return &Preferences{store: store}
}

// Enabled is the old notificationEnabled for one reader: their stored choice
// if they made one, otherwise the registry default.
//
// Mail a reader cannot turn off (admin.manual_email) is always enabled and
// never touches the database: nothing may filter on it. A type the registry
// does not know is an error rather than a guess.
func (p *Preferences) Enabled(ctx context.Context, userID int64, t Type) (bool, error) {
	spec, ok := Lookup(string(t))
	if !ok {
		return false, fmt.Errorf("unknown notification type %q", t)
	}
	if !spec.Optional {
		return true, nil
	}
	chosen, err := p.store.Chosen(ctx, []int64{userID}, t)
	if err != nil {
		return false, fmt.Errorf("reading %s preference: %w", t, err)
	}
	if v, ok := chosen[userID]; ok {
		return v, nil
	}
	return spec.Default, nil
}

// Filter keeps the recipients who want t, in their original order, applying
// the same rule as Enabled with one query for the whole list. This is the old
// publisher's filtering for a recipient list that did not come from one of
// the audience queries.
func (p *Preferences) Filter(ctx context.Context, recipients []Recipient, t Type) ([]Recipient, error) {
	spec, ok := Lookup(string(t))
	if !ok {
		return nil, fmt.Errorf("unknown notification type %q", t)
	}
	if !spec.Optional {
		return append([]Recipient(nil), recipients...), nil
	}
	if len(recipients) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(recipients))
	for i, r := range recipients {
		ids[i] = r.ID
	}
	chosen, err := p.store.Chosen(ctx, ids, t)
	if err != nil {
		return nil, fmt.Errorf("reading %s preferences: %w", t, err)
	}
	var out []Recipient
	for _, r := range recipients {
		want, made := chosen[r.ID]
		if !made {
			want = spec.Default
		}
		if want {
			out = append(out, r)
		}
	}
	return out, nil
}

// Effective is the old getEffectivePreferences: for every optional type, the
// reader's stored choice or the registry default. It is what the account
// page (E44) shows.
func (p *Preferences) Effective(ctx context.Context, userID int64) (map[Type]bool, error) {
	chosen, err := p.store.UserChoices(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("reading notification preferences: %w", err)
	}
	out := make(map[Type]bool)
	for _, t := range OptionalTypes() {
		if v, ok := chosen[t]; ok {
			out[t] = v
		} else {
			out[t] = DefaultFor(t)
		}
	}
	return out, nil
}

// Set records one choice (the old setPreference). It takes a user id, not a
// session, so the unsubscribe link, which proves who the reader is with a
// signed token and no login, uses the same path as the account page. A type
// that is not optional is refused with ErrNotOptional.
func (p *Preferences) Set(ctx context.Context, userID int64, t Type, enabled bool) error {
	if !IsOptional(string(t)) {
		return ErrNotOptional
	}
	if err := p.store.SetPreference(ctx, userID, t, enabled); err != nil {
		return fmt.Errorf("saving %s preference: %w", t, err)
	}
	return nil
}
