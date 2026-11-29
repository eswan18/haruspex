package notify

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func newTestNotifier(store *MemStore, pub Publisher) *Notifier {
	return NewNotifier(store, pub, testBuilder(), quietLog())
}

func officePool() *MemStore {
	return &MemStore{
		Users: []MemUser{
			{ID: 7, Email: "author@example.com", Name: "Author"},
			{ID: 11, Email: "alice@example.com", Name: "Alice"},
			{ID: 12, Email: "bob@example.com", Name: "Bob"},
			{ID: 13, Email: "carol@example.com", Name: "Carol", Deactivated: true},
			{ID: 14, Email: "dave@example.com", Name: "Dave"},
		},
		Members: map[int64][]int64{3: {7, 11, 12, 13, 14}},
		Prefs:   map[int64]map[Type]bool{14: {PropAdded: false}},
	}
}

var propNotice = PropAddedNotice{AuthorID: 7, PropAddedInput: PropAddedInput{
	CompetitionID: 3, CompetitionName: "Office Pool", PropID: 42, PropText: "It snows."}}

// Ported from prop-added.test.ts.
func TestPropAddedPublishesOneEventPerRecipientWithOneCorrelationID(t *testing.T) {
	rec := &Recording{}
	n := newTestNotifier(officePool(), rec)
	n.PropAdded(context.Background(), propNotice)

	evs := rec.Events()
	// The author, the deactivated member and the opted-out member are out.
	if len(evs) != 2 {
		t.Fatalf("events = %d, want 2", len(evs))
	}
	for i, email := range []string{"alice@example.com", "bob@example.com"} {
		if len(evs[i].Notify) != 1 || evs[i].Notify[0].Email != email {
			t.Errorf("event %d notify = %+v", i, evs[i].Notify)
		}
		if evs[i].CorrelationID == "" || evs[i].CorrelationID != evs[0].CorrelationID {
			t.Errorf("event %d correlation id = %q", i, evs[i].CorrelationID)
		}
		if evs[i].NotifyLink != "https://haruspex.test/competitions/3/props/42" || evs[i].ManageLink != "https://haruspex.test/account" {
			t.Errorf("event %d links = %q %q", i, evs[i].NotifyLink, evs[i].ManageLink)
		}
	}
}

func TestPropAddedPublishesNothingWhenThereIsNobody(t *testing.T) {
	rec := &Recording{}
	n := newTestNotifier(&MemStore{}, rec)
	n.PropAdded(context.Background(), propNotice)
	if len(rec.Events()) != 0 {
		t.Error("published to nobody")
	}
}

// SWALLOW style: the prop stands whatever happens.
func TestPropAddedNeverReportsAFailure(t *testing.T) {
	t.Run("one publish fails, the others still go", func(t *testing.T) {
		rec := &Recording{FailFor: func(e Event) error {
			if e.Notify[0].Email == "alice@example.com" {
				return errors.New("topic gone")
			}
			return nil
		}}
		newTestNotifier(officePool(), rec).PropAdded(context.Background(), propNotice)
		if evs := rec.Events(); len(evs) != 1 || evs[0].Notify[0].Email != "bob@example.com" {
			t.Fatalf("events = %+v", evs)
		}
	})
	t.Run("audience cannot be resolved", func(t *testing.T) {
		store := officePool()
		store.AudienceErr = errors.New("db down")
		rec := &Recording{}
		newTestNotifier(store, rec).PropAdded(context.Background(), propNotice)
		if len(rec.Events()) != 0 {
			t.Error("published despite no audience")
		}
	})
	t.Run("every publish fails (pub/sub unconfigured)", func(t *testing.T) {
		pub := NewPublisher("", "", quietLog())
		newTestNotifier(officePool(), pub).PropAdded(context.Background(), propNotice)
	})
	t.Run("no JWT secret (Q6 in the old app: an unhandled rejection)", func(t *testing.T) {
		rec := &Recording{}
		n := newTestNotifier(officePool(), rec)
		n.Builder.Signer = NewSigner("")
		n.PropAdded(context.Background(), propNotice)
		if len(rec.Events()) != 0 {
			t.Error("published without a secret")
		}
	})
}

func TestPropAddedLogsCountsAndNoBodies(t *testing.T) {
	var buf bytes.Buffer
	n := newTestNotifier(officePool(), &Recording{FailFor: func(e Event) error {
		if e.Notify[0].Name == "Bob" {
			return errors.New("nope")
		}
		return nil
	}})
	n.Log = slog.New(slog.NewTextHandler(&buf, nil))
	n.PropAdded(context.Background(), propNotice)
	out := buf.String()
	for _, want := range []string{"New prop announced", "recipients=2", "failed=1", "Failed to publish competition.prop_added event"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	for _, secret := range []string{"It snows.", "unsubscribe", "alice@example.com", "t=1"} {
		if strings.Contains(out, secret) {
			t.Errorf("log contains %q:\n%s", secret, out)
		}
	}
}

func memberNotice(private bool) MemberAddedNotice {
	var in MemberAddedNotice
	in.Competition.ID, in.Competition.Name, in.Competition.Private = 3, "Office Pool", private
	in.Added = Recipient{ID: 7, Email: "alice@example.com", Name: "Alice"}
	return in
}

func TestMemberAddedIsSwallowedAndFiltered(t *testing.T) {
	ctx := context.Background()
	t.Run("private and wanted: published", func(t *testing.T) {
		rec := &Recording{}
		newTestNotifier(&MemStore{}, rec).MemberAdded(ctx, memberNotice(true))
		if len(rec.Events()) != 1 {
			t.Fatal("want one event")
		}
	})
	t.Run("public competition: nothing", func(t *testing.T) {
		rec := &Recording{}
		newTestNotifier(&MemStore{}, rec).MemberAdded(ctx, memberNotice(false))
		if len(rec.Events()) != 0 {
			t.Error("public competition mailed")
		}
	})
	t.Run("opted out: still added, no mail", func(t *testing.T) {
		rec := &Recording{}
		store := &MemStore{Prefs: map[int64]map[Type]bool{7: {MemberAdded: false}}}
		newTestNotifier(store, rec).MemberAdded(ctx, memberNotice(true))
		if len(rec.Events()) != 0 {
			t.Error("opted-out reader mailed")
		}
	})
	t.Run("publish failure does not surface", func(t *testing.T) {
		newTestNotifier(&MemStore{}, &Recording{Err: errors.New("down")}).MemberAdded(ctx, memberNotice(true))
		newTestNotifier(&MemStore{}, NewPublisher("", "", quietLog())).MemberAdded(ctx, memberNotice(true))
	})
	t.Run("preference lookup failure does not surface", func(t *testing.T) {
		rec := &Recording{}
		newTestNotifier(&MemStore{ChosenErr: errors.New("db")}, rec).MemberAdded(ctx, memberNotice(true))
		if len(rec.Events()) != 0 {
			t.Error("published despite unknown preference")
		}
	})
}

// REPORT style: the one-to-one email fails when the publish does.
func TestManualEmailReportsPublishFailure(t *testing.T) {
	in := ManualEmailNotice{Email: "alice@example.com", Name: "Alice", Subject: "Hi", Body: "Body text", SenderID: 1, TargetUserID: 11}
	rec := &Recording{}
	id, err := newTestNotifier(&MemStore{}, rec).ManualEmail(context.Background(), in)
	if err != nil || id != fixedID || len(rec.Events()) != 1 {
		t.Fatalf("ok path: %q, %v, %d events", id, err, len(rec.Events()))
	}
	boom := errors.New("topic gone")
	if _, err := newTestNotifier(&MemStore{}, &Recording{Err: boom}).ManualEmail(context.Background(), in); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the publish error", err)
	}
	// With Pub/Sub unconfigured (local dev) it also reports.
	if _, err := newTestNotifier(&MemStore{}, NewPublisher("", "", quietLog())).ManualEmail(context.Background(), in); err == nil {
		t.Fatal("unconfigured pub/sub must fail the one-to-one email")
	}
}

func TestManualEmailLogNeverCarriesTheMessage(t *testing.T) {
	var buf bytes.Buffer
	n := newTestNotifier(&MemStore{}, &Recording{})
	n.Log = slog.New(slog.NewTextHandler(&buf, nil))
	n.ManualEmail(context.Background(), ManualEmailNotice{Email: "alice@example.com", Subject: "Secret subject", Body: "Secret body"})
	if out := buf.String(); strings.Contains(out, "Secret") || strings.Contains(out, "alice@example.com") || !strings.Contains(out, "Manual email queued") {
		t.Errorf("log = %s", out)
	}
}

func announceInput(test bool) AnnounceInput {
	return AnnounceInput{
		Admin:        Recipient{ID: 1, Email: "admin@example.com", Name: "Admin"},
		Announcement: AnnouncementContent{Subject: "s", Body: "b"},
		Test:         test,
	}
}

func announceStore() *MemStore {
	return &MemStore{
		Users: []MemUser{
			{ID: 1, Email: "admin@example.com", Name: "Admin"},
			{ID: 2, Email: "two@example.com", Name: "Two"},
			{ID: 3, Email: "three@example.com", Name: "Three"},
		},
		Prefs: map[int64]map[Type]bool{3: {Announcement: false}, 1: {Announcement: false}},
	}
}

func TestAnnounceSendsOneEventPerRecipientWithASharedCorrelationID(t *testing.T) {
	store := announceStore()
	delete(store.Prefs, 1) // sender hears it too
	rec := &Recording{}
	res, err := newTestNotifier(store, rec).Announce(context.Background(), announceInput(false))
	if err != nil || res.Recipients != 2 || res.Queued != 2 || res.Failed != 0 || res.CorrelationID != fixedID {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	for _, e := range rec.Events() {
		if e.CorrelationID != fixedID || len(e.Notify) != 1 {
			t.Errorf("event = %+v", e)
		}
	}
	size, err := newTestNotifier(store, rec).AnnouncementAudienceSize(context.Background(), 1)
	if err != nil || size != 2 {
		t.Errorf("size = %d, %v", size, err)
	}
}

func TestAnnounceTestGoesToTheAdminAloneWhateverTheirPreference(t *testing.T) {
	store := announceStore() // admin (id 1) has announcements off
	rec := &Recording{}
	res, err := newTestNotifier(store, rec).Announce(context.Background(), announceInput(true))
	if err != nil || res.Queued != 1 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	evs := rec.Events()
	if len(evs) != 1 || evs[0].Notify[0].Email != "admin@example.com" || evs[0].Notify[0].UnsubscribeURL == "" {
		t.Fatalf("events = %+v", evs)
	}
	in := announceInput(true)
	in.Admin.Email = "   "
	if _, err := newTestNotifier(store, rec).Announce(context.Background(), in); !errors.Is(err, ErrNoTestAddress) {
		t.Errorf("err = %v, want ErrNoTestAddress", err)
	}
}

func TestAnnounceCountsFailuresAndReportsNoneQueued(t *testing.T) {
	store := announceStore()
	delete(store.Prefs, 1)
	ctx := context.Background()

	partial := &Recording{FailFor: func(e Event) error {
		if e.Notify[0].Email == "two@example.com" {
			return errors.New("nope")
		}
		return nil
	}}
	res, err := newTestNotifier(store, partial).Announce(ctx, announceInput(false))
	if err != nil || res.Queued != 1 || res.Failed != 1 {
		t.Fatalf("partial: %+v, %v (success with a count of failures)", res, err)
	}

	none := &Recording{Err: errors.New("down")}
	res, err = newTestNotifier(store, none).Announce(ctx, announceInput(false))
	if !errors.Is(err, ErrNoneQueued) || res.Failed != 2 {
		t.Fatalf("none: %+v, %v", res, err)
	}

	// Nobody to send to is success {0, 0}, not an error.
	res, err = newTestNotifier(&MemStore{}, &Recording{Err: errors.New("down")}).Announce(ctx, announceInput(false))
	if err != nil || res.Recipients != 0 || res.Queued != 0 {
		t.Fatalf("empty: %+v, %v", res, err)
	}

	broken := announceStore()
	broken.AudienceErr = errors.New("db down")
	if _, err := newTestNotifier(broken, &Recording{}).Announce(ctx, announceInput(false)); err == nil || errors.Is(err, ErrNoneQueued) {
		t.Fatalf("audience failure err = %v", err)
	}
	if _, err := newTestNotifier(broken, &Recording{}).AnnouncementAudienceSize(ctx, 1); err == nil {
		t.Error("size should report the failure")
	}
}

func TestAnnounceWithoutASecretFailsRatherThanSendingBrokenLinks(t *testing.T) {
	n := newTestNotifier(announceStore(), &Recording{})
	n.Builder.Signer = NewSigner("")
	if _, err := n.Announce(context.Background(), announceInput(true)); err == nil || errors.Is(err, ErrNoneQueued) {
		t.Fatalf("err = %v", err)
	}
}

func TestACancelledContextFailsPublishesLikeAnyOther(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	rec := &Recording{FailFor: func(Event) error { return ctx.Err() }}
	res := PublishAll(ctx, rec, quietLog(), []Event{sampleEvent()})
	if len(res.Failed) != 1 {
		t.Fatalf("res = %+v", res)
	}
}
