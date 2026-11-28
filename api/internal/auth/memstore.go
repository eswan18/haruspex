package auth

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/eswan18/haruspex/api/internal/ops"
)

// MemoryUserStore is a UserStore held in memory. It exists for tests: this
// package's, and any other package's that needs sign-in to work without a
// database. It is safe for concurrent use and copies rows in and out, so a
// test cannot change a stored user by accident.
type MemoryUserStore struct {
	mu     sync.Mutex
	nextID int64
	users  map[int64]ops.User
	days   map[int64]map[string]int // user -> day -> times recorded

	// FindErr, CreateErr, SyncErr and ActiveDayErr, when set, are returned
	// by the matching methods in place of doing anything. Set them before
	// the code under test runs.
	FindErr      error
	CreateErr    error
	SyncErr      error
	ActiveDayErr error
}

var _ UserStore = (*MemoryUserStore)(nil)

// NewMemoryUserStore returns an empty store. Ids start at 1.
func NewMemoryUserStore() *MemoryUserStore {
	return &MemoryUserStore{nextID: 1, users: map[int64]ops.User{}, days: map[int64]map[string]int{}}
}

// Add stores u and returns it as stored. A zero ID is assigned the next
// one; zero timestamps become the current time.
func (m *MemoryUserStore) Add(u ops.User) ops.User {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u.ID == 0 {
		u.ID = m.nextID
	}
	if u.ID >= m.nextID {
		m.nextID = u.ID + 1
	}
	now := time.Now().UTC()
	if u.CreatedAt.IsZero() {
		u.CreatedAt = now
	}
	if u.UpdatedAt.IsZero() {
		u.UpdatedAt = now
	}
	m.users[u.ID] = cloneUser(u)
	return cloneUser(u)
}

// Update applies change to the stored user with that id; it reports whether
// the user exists.
func (m *MemoryUserStore) Update(id int64, change func(*ops.User)) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return false
	}
	change(&u)
	m.users[id] = cloneUser(u)
	return true
}

// Delete removes a user.
func (m *MemoryUserStore) Delete(id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.users, id)
}

// Len is how many users are stored.
func (m *MemoryUserStore) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.users)
}

// ActiveDayWrites is how many times RecordActiveDay was called for that
// user and day.
func (m *MemoryUserStore) ActiveDayWrites(userID int64, day string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.days[userID][day]
}

// FindByIDPSubject implements UserStore.
func (m *MemoryUserStore) FindByIDPSubject(_ context.Context, sub string) (*ops.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FindErr != nil {
		return nil, m.FindErr
	}
	for _, u := range m.users {
		if u.IDPUserID != nil && *u.IDPUserID == sub {
			c := cloneUser(u)
			return &c, nil
		}
	}
	return nil, nil
}

// FindByID implements UserStore.
func (m *MemoryUserStore) FindByID(_ context.Context, id int64) (*ops.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FindErr != nil {
		return nil, m.FindErr
	}
	u, ok := m.users[id]
	if !ok {
		return nil, nil
	}
	c := cloneUser(u)
	return &c, nil
}

// CreateFromClaims implements UserStore. Like the real table, it refuses a
// second row for the same subject.
func (m *MemoryUserStore) CreateFromClaims(_ context.Context, n NewUser) (*ops.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.CreateErr != nil {
		return nil, m.CreateErr
	}
	for _, u := range m.users {
		if u.IDPUserID != nil && *u.IDPUserID == n.IDPUserID {
			return nil, errors.New("duplicate idp_user_id")
		}
	}
	now := time.Now().UTC()
	sub := n.IDPUserID
	u := ops.User{
		ID: m.nextID, Name: n.Name, Email: n.Email, IDPUserID: &sub,
		Username: n.Username, PictureURL: n.PictureURL, CreatedAt: now, UpdatedAt: now,
	}
	m.nextID++
	m.users[u.ID] = cloneUser(u)
	c := cloneUser(u)
	return &c, nil
}

// SyncFromClaims implements UserStore.
func (m *MemoryUserStore) SyncFromClaims(_ context.Context, id int64, p ProfileSync) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.SyncErr != nil {
		return m.SyncErr
	}
	u, ok := m.users[id]
	if !ok {
		return nil // an UPDATE matching no row is not an error
	}
	u.Username = p.Username
	u.PictureURL = p.PictureURL
	if p.Email != nil {
		u.Email = *p.Email
	}
	if p.Name != nil {
		u.Name = *p.Name
	}
	m.users[id] = cloneUser(u)
	return nil
}

// RecordActiveDay implements UserStore.
func (m *MemoryUserStore) RecordActiveDay(_ context.Context, userID int64, day string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ActiveDayErr != nil {
		return m.ActiveDayErr
	}
	if m.days[userID] == nil {
		m.days[userID] = map[string]int{}
	}
	m.days[userID][day]++
	return nil
}

func cloneUser(u ops.User) ops.User {
	u.DeactivatedAt = clonePtr(u.DeactivatedAt)
	u.IDPUserID = clonePtr(u.IDPUserID)
	u.Username = clonePtr(u.Username)
	u.PictureURL = clonePtr(u.PictureURL)
	return u
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
