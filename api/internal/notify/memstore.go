package notify

import (
	"context"
	"sort"
	"sync"
)

// MemUser is a user as MemStore knows one.
type MemUser struct {
	ID          int64
	Email, Name string
	Deactivated bool
	IsTest      bool
}

// MemStore is an in-memory Store for tests, here rather than in a _test file
// so other packages' tests can use it. It applies the same rules as the SQL:
// the registry default stands in for a missing row, and deactivated users,
// the author, and (for announcements) test accounts and empty addresses are
// dropped.
//
// Set the Err fields to make a method fail. Safe for concurrent use.
type MemStore struct {
	mu sync.Mutex

	Users []MemUser
	// Members maps a competition id to its member user ids.
	Members map[int64][]int64
	// Prefs holds the stored choices: the rows that exist.
	Prefs map[int64]map[Type]bool

	// ChosenErr, AudienceErr and SetErr, when non-nil, are returned by the
	// matching methods.
	ChosenErr, AudienceErr, SetErr error

	// Sets records every SetPreference call in order.
	Sets []MemSet
}

// MemSet is one recorded SetPreference call.
type MemSet struct {
	UserID  int64
	Type    Type
	Enabled bool
}

var _ Store = (*MemStore)(nil)

// Chosen implements PreferenceStore.
func (m *MemStore) Chosen(_ context.Context, userIDs []int64, t Type) (map[int64]bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ChosenErr != nil {
		return nil, m.ChosenErr
	}
	out := map[int64]bool{}
	for _, id := range userIDs {
		if v, ok := m.Prefs[id][t]; ok {
			out[id] = v
		}
	}
	return out, nil
}

// UserChoices implements PreferenceStore.
func (m *MemStore) UserChoices(_ context.Context, userID int64) (map[Type]bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ChosenErr != nil {
		return nil, m.ChosenErr
	}
	out := map[Type]bool{}
	for k, v := range m.Prefs[userID] {
		out[k] = v
	}
	return out, nil
}

// SetPreference implements PreferenceStore.
func (m *MemStore) SetPreference(_ context.Context, userID int64, t Type, enabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.SetErr != nil {
		return m.SetErr
	}
	if m.Prefs == nil {
		m.Prefs = map[int64]map[Type]bool{}
	}
	if m.Prefs[userID] == nil {
		m.Prefs[userID] = map[Type]bool{}
	}
	m.Prefs[userID][t] = enabled
	m.Sets = append(m.Sets, MemSet{userID, t, enabled})
	return nil
}

func (m *MemStore) wants(id int64, t Type) bool {
	if v, ok := m.Prefs[id][t]; ok {
		return v
	}
	return DefaultFor(t)
}

// PropAddedAudience implements AudienceStore.
func (m *MemStore) PropAddedAudience(_ context.Context, authorID, competitionID int64) ([]Recipient, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.AudienceErr != nil {
		return nil, m.AudienceErr
	}
	member := map[int64]bool{}
	for _, id := range m.Members[competitionID] {
		member[id] = true
	}
	var out []Recipient
	for _, u := range m.Users {
		if member[u.ID] && !u.Deactivated && u.ID != authorID && m.wants(u.ID, PropAdded) {
			out = append(out, Recipient{u.ID, u.Email, u.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// AnnouncementAudience implements AudienceStore.
func (m *MemStore) AnnouncementAudience(_ context.Context, _ int64) ([]Recipient, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.AudienceErr != nil {
		return nil, m.AudienceErr
	}
	var out []Recipient
	for _, u := range m.Users {
		if !u.Deactivated && !u.IsTest && u.Email != "" && m.wants(u.ID, Announcement) {
			out = append(out, Recipient{u.ID, u.Email, u.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// AnnouncementAudienceSize implements AudienceStore.
func (m *MemStore) AnnouncementAudienceSize(ctx context.Context, adminID int64) (int, error) {
	r, err := m.AnnouncementAudience(ctx, adminID)
	return len(r), err
}
