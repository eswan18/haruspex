package notify

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// The semantics of notificationEnabled(): a row exists only where the reader
// chose; otherwise the registry default; mail a reader cannot turn off is
// always enabled.
func TestEnabled(t *testing.T) {
	tests := []struct {
		name  string
		prefs map[int64]map[Type]bool
		typ   Type
		want  bool
	}{
		{"no row follows the default (on)", nil, PropAdded, true},
		{"explicit off", map[int64]map[Type]bool{1: {PropAdded: false}}, PropAdded, false},
		{"explicit on", map[int64]map[Type]bool{1: {PropAdded: true}}, PropAdded, true},
		{"another type's choice does not count", map[int64]map[Type]bool{1: {MemberAdded: false}}, PropAdded, true},
		{"another reader's choice does not count", map[int64]map[Type]bool{2: {PropAdded: false}}, PropAdded, true},
		{"announcement off", map[int64]map[Type]bool{1: {Announcement: false}}, Announcement, false},
		{"manual email is always on", map[int64]map[Type]bool{1: {ManualEmail: false}}, ManualEmail, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := NewPreferences(&MemStore{Prefs: tc.prefs})
			got, err := p.Enabled(context.Background(), 1, tc.typ)
			if err != nil || got != tc.want {
				t.Fatalf("Enabled = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestEnabledManualEmailNeverReadsTheStore(t *testing.T) {
	p := NewPreferences(&MemStore{ChosenErr: errors.New("db down")})
	got, err := p.Enabled(context.Background(), 1, ManualEmail)
	if err != nil || !got {
		t.Fatalf("Enabled(manual) = %v, %v; nothing may filter on it", got, err)
	}
}

func TestEnabledUnknownTypeAndStoreFailure(t *testing.T) {
	p := NewPreferences(&MemStore{})
	if _, err := p.Enabled(context.Background(), 1, "competition.prop_removed"); err == nil {
		t.Error("unknown type should be an error, not a guess")
	}
	boom := errors.New("db down")
	p = NewPreferences(&MemStore{ChosenErr: boom})
	if _, err := p.Enabled(context.Background(), 1, PropAdded); !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to wrap the store error", err)
	}
}

func TestFilterKeepsWhoWantsItInOrder(t *testing.T) {
	carol := Recipient{ID: 13, Email: "carol@example.com", Name: "Carol"}
	store := &MemStore{Prefs: map[int64]map[Type]bool{
		11: {PropAdded: false},                        // opted out
		12: {PropAdded: true},                         // chose on
		13: {Announcement: false, ManualEmail: false}, // other types only
	}}
	p := NewPreferences(store)
	got, err := p.Filter(context.Background(), []Recipient{alice, bob, carol}, PropAdded)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Recipient{bob, carol}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Filter = %v, want %v", got, want)
	}
	// Mail that cannot be turned off is never filtered.
	all, err := p.Filter(context.Background(), []Recipient{alice, bob}, ManualEmail)
	if err != nil || len(all) != 2 {
		t.Fatalf("Filter(manual) = %v, %v", all, err)
	}
	none, err := p.Filter(context.Background(), nil, PropAdded)
	if err != nil || len(none) != 0 {
		t.Fatalf("Filter(nil) = %v, %v", none, err)
	}
}

func TestEffectiveListsEveryOptionalTypeWithDefaultsStandingIn(t *testing.T) {
	store := &MemStore{Prefs: map[int64]map[Type]bool{1: {Announcement: false, ManualEmail: false}}}
	got, err := NewPreferences(store).Effective(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	want := map[Type]bool{MemberAdded: true, PropAdded: true, Announcement: false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Effective = %v, want %v (never admin.manual_email)", got, want)
	}
}

func TestSetStoresEvenWhenItEqualsTheDefault(t *testing.T) {
	store := &MemStore{}
	p := NewPreferences(store)
	if err := p.Set(context.Background(), 1, PropAdded, true); err != nil {
		t.Fatal(err)
	}
	// A choice is stored because it was made, which is what keeps a later
	// default change from moving this reader.
	if want := []MemSet{{1, PropAdded, true}}; !reflect.DeepEqual(store.Sets, want) {
		t.Fatalf("writes = %v, want %v", store.Sets, want)
	}
	if err := p.Set(context.Background(), 1, ManualEmail, false); !errors.Is(err, ErrNotOptional) {
		t.Errorf("Set(manual) err = %v, want ErrNotOptional", err)
	}
	if err := p.Set(context.Background(), 1, "nope", false); !errors.Is(err, ErrNotOptional) {
		t.Errorf("Set(unknown) err = %v, want ErrNotOptional", err)
	}
	if len(store.Sets) != 1 {
		t.Error("a refused type must write nothing")
	}
}

// Ported from preferences.test.ts (manageLink).
func TestManageLink(t *testing.T) {
	b := testBuilder()
	if got := b.ManageLink(PropAdded); got != "https://haruspex.test/account" {
		t.Errorf("ManageLink(prop_added) = %q", got)
	}
	// comms prints the footer link only when one arrives, so withholding it
	// is what keeps an unmanageable email from offering to be managed.
	if got := b.ManageLink(ManualEmail); got != "" {
		t.Errorf("ManageLink(manual_email) = %q, want none", got)
	}
}

// The in-memory audience queries apply the same rules as the SQL
// (announcement.container.test.ts, prop-added.container.test.ts).
func TestMemStoreAudiences(t *testing.T) {
	store := &MemStore{
		Users: []MemUser{
			{ID: 1, Email: "admin@x", Name: "Admin"},
			{ID: 2, Email: "two@x", Name: "Two"},
			{ID: 3, Email: "three@x", Name: "Three"},
			{ID: 4, Email: "four@x", Name: "Four", Deactivated: true},
			{ID: 5, Email: "", Name: "Five"},
			{ID: 6, Email: "six@x", Name: "Six"},
		},
		Members: map[int64][]int64{9: {1, 2, 3, 4, 5, 6}},
		Prefs: map[int64]map[Type]bool{
			3: {Announcement: false, PropAdded: false},
			6: {Announcement: true},
			2: {PropAdded: false, Announcement: true},
		},
	}
	ctx := context.Background()
	ann, _ := store.AnnouncementAudience(ctx, 1)
	var ids []int64
	for _, r := range ann {
		ids = append(ids, r.ID)
	}
	// sender included; opted out, deactivated and blank-address users out.
	if want := []int64{1, 2, 6}; !reflect.DeepEqual(ids, want) {
		t.Errorf("announcement audience = %v, want %v", ids, want)
	}
	if n, _ := store.AnnouncementAudienceSize(ctx, 1); n != 3 {
		t.Errorf("size = %d, want 3", n)
	}
	props, _ := store.PropAddedAudience(ctx, 1, 9)
	ids = nil
	for _, r := range props {
		ids = append(ids, r.ID)
	}
	// author out, opted out (2, 3) out, deactivated out; the blank address
	// (5) is NOT filtered here (Q13).
	if want := []int64{5, 6}; !reflect.DeepEqual(ids, want) {
		t.Errorf("prop-added audience = %v, want %v", ids, want)
	}
}
