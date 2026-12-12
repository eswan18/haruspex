package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// ctxPublisher is a fake publisher that, unlike Recording, honours the
// context it is given, as the real one does: a publish on a done context
// fails with the context's error. before, when set, runs first (with the
// count of publishes so far, from 1) and may block or fail.
type ctxPublisher struct {
	concurrent bool
	before     func(ctx context.Context, n int, e Event) error

	mu     sync.Mutex
	calls  int
	events []Event
}

func (p *ctxPublisher) Concurrent() bool { return p.concurrent }

func (p *ctxPublisher) Publish(ctx context.Context, e Event) (string, error) {
	p.mu.Lock()
	p.calls++
	n := p.calls
	p.mu.Unlock()
	if p.before != nil {
		if err := p.before(ctx, n, e); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, stamp(e))
	return fmt.Sprintf("msg-%d", n), nil
}

func (p *ctxPublisher) published() []Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Event(nil), p.events...)
}

// crowd is a store whose announcement audience is n users, ids 101 on.
func crowd(n int) *MemStore {
	s := &MemStore{}
	for i := range n {
		id := int64(101 + i)
		s.Users = append(s.Users, MemUser{ID: id, Email: fmt.Sprintf("reader%d@example.com", id), Name: fmt.Sprintf("Reader %d", id)})
	}
	return s
}

// syncBuffer is a log destination tests can read while a fan-out writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// lines parses a JSON log into its records.
func (b *syncBuffer) lines(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(b.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line is not JSON: %v: %s", err, line)
		}
		out = append(out, m)
	}
	return out
}

func jsonLogged(n *Notifier) *syncBuffer {
	buf := &syncBuffer{}
	n.Log = slog.New(slog.NewJSONHandler(buf, nil))
	return buf
}

// failedUserIDs is the user ids of the "Failed to publish" lines.
func failedUserIDs(t *testing.T, recs []map[string]any, correlationID string) map[int64]bool {
	t.Helper()
	got := map[int64]bool{}
	for _, r := range recs {
		msg, _ := r["msg"].(string)
		if !strings.HasPrefix(msg, "Failed to publish ") {
			continue
		}
		if r["correlationId"] != correlationID {
			t.Errorf("failure line with correlationId %v, want %s: %v", r["correlationId"], correlationID, r)
		}
		uid, ok := r["userId"].(float64)
		if !ok {
			t.Errorf("failure line without a userId: %v", r)
			continue
		}
		if r["eventId"] != EventID(correlationID, int64(uid)) {
			t.Errorf("failure line eventId = %v, want EventID(%s, %v)", r["eventId"], correlationID, uid)
		}
		got[int64(uid)] = true
	}
	return got
}

func summaryLine(t *testing.T, recs []map[string]any) map[string]any {
	t.Helper()
	for _, r := range recs {
		if r["msg"] == "Announcement queued" {
			return r
		}
	}
	t.Fatalf("no summary line in %v", recs)
	return nil
}

func TestAnnounceFinishesWhenTheRequestIsCancelledMidway(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		t.Run(fmt.Sprintf("concurrent=%v", concurrent), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// The admin's browser goes away during the third publish.
			pub := &ctxPublisher{concurrent: concurrent, before: func(_ context.Context, n int, _ Event) error {
				if n == 3 {
					cancel()
				}
				return nil
			}}
			n := newTestNotifier(crowd(30), pub)
			buf := jsonLogged(n)

			res, err := n.Announce(ctx, announceInput(false))
			if err != nil || res.Recipients != 30 || res.Queued != 30 || res.Failed != 0 {
				t.Fatalf("res = %+v, err = %v; want all 30 queued", res, err)
			}
			if got := len(pub.published()); got != 30 {
				t.Fatalf("published %d, want 30", got)
			}
			s := summaryLine(t, buf.lines(t))
			if s["requestEnded"] != true || s["queued"] != float64(30) || s["failed"] != float64(0) {
				t.Errorf("summary = %v", s)
			}
		})
	}
}

func TestAnnounceIgnoresARequestDeadlineThatHasAlreadyPassed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	pub := &ctxPublisher{}
	res, err := newTestNotifier(crowd(3), pub).Announce(ctx, announceInput(false))
	if err != nil || res.Queued != 3 || len(pub.published()) != 3 {
		t.Fatalf("res = %+v, err = %v, published %d", res, err, len(pub.published()))
	}
}

func TestAnnounceStopsAtTheFanOutsOwnDeadline(t *testing.T) {
	// The first two go out; the third hangs until the deadline; the last two
	// are never tried.
	pub := &ctxPublisher{before: func(ctx context.Context, n int, _ Event) error {
		if n == 3 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}}
	n := newTestNotifier(crowd(5), pub)
	n.fanOutTimeout = func(events, width int) time.Duration {
		if events != 5 || width != 1 {
			t.Errorf("fanOutTimeout(%d, %d), want (5, 1)", events, width)
		}
		return 50 * time.Millisecond
	}
	buf := jsonLogged(n)

	start := time.Now()
	res, err := n.Announce(context.Background(), announceInput(false))
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("Announce took %v; the deadline did not stop it", took)
	}
	if err != nil || res.Queued != 2 || res.Failed != 3 {
		t.Fatalf("res = %+v, err = %v; want 2 queued, 3 failed", res, err)
	}
	if pub.calls != 3 {
		t.Errorf("publish called %d times, want 3 (none after the deadline)", pub.calls)
	}
	recs := buf.lines(t)
	if got := failedUserIDs(t, recs, fixedID); len(got) != 3 || !got[103] || !got[104] || !got[105] {
		t.Errorf("failed user ids = %v, want 103, 104, 105", got)
	}
	s := summaryLine(t, recs)
	if s["level"] != "WARN" || s["queued"] != float64(2) || s["failed"] != float64(3) ||
		s["stoppedBy"] != errFanOutDeadline.Error() || s["requestEnded"] != false {
		t.Errorf("summary = %v", s)
	}
}

func TestDrainStopsAFanOutAndLogsWhoItMissed(t *testing.T) {
	started := make(chan struct{})
	var once sync.Once
	// Pub/Sub hangs: every publish waits for its context.
	pub := &ctxPublisher{concurrent: true, before: func(ctx context.Context, _ int, _ Event) error {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return ctx.Err()
	}}
	n := newTestNotifier(crowd(20), pub)
	buf := jsonLogged(n)

	type outcome struct {
		res AnnounceResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := n.Announce(context.Background(), announceInput(false))
		done <- outcome{res, err}
	}()
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	n.Drain(ctx)

	// Drain returns only once the summary is written.
	recs := buf.lines(t)
	s := summaryLine(t, recs)
	if s["stoppedBy"] != errShuttingDown.Error() || s["failed"] != float64(20) {
		t.Errorf("summary = %v", s)
	}
	got := failedUserIDs(t, recs, fixedID)
	for id := int64(101); id <= 120; id++ {
		if !got[id] {
			t.Errorf("user %d missed but not logged", id)
		}
	}
	select {
	case o := <-done:
		if !errors.Is(o.err, ErrNoneQueued) || o.res.Failed != 20 {
			t.Errorf("Announce = %+v, %v", o.res, o.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Announce did not return after Drain")
	}
}

func TestDrainLetsAFanOutFinishWithinItsGrace(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	pub := &ctxPublisher{before: func(context.Context, int, Event) error {
		once.Do(func() { close(started) })
		<-release
		return nil
	}}
	n := newTestNotifier(crowd(3), pub)
	done := make(chan AnnounceResult, 1)
	go func() {
		res, _ := n.Announce(context.Background(), announceInput(false))
		done <- res
	}()
	<-started
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(release)
	}()
	n.Drain(context.Background())
	if res := <-done; res.Queued != 3 || res.Failed != 0 {
		t.Errorf("res = %+v; Drain should have waited, not cancelled", res)
	}
	// Nothing running: returns at once, and again.
	n.Drain(context.Background())
}

func TestEveryFailureIsLoggedByUserIDAndNoLineCarriesAnAddressOrTheMessage(t *testing.T) {
	failing := map[int64]bool{102: true, 105: true}
	pub := &ctxPublisher{concurrent: true, before: func(_ context.Context, _ int, e Event) error {
		if failing[e.RecipientID] {
			return errors.New("Pub/Sub answered 503: UNAVAILABLE")
		}
		return nil
	}}
	n := newTestNotifier(crowd(6), pub)
	buf := jsonLogged(n)
	in := announceInput(false)
	in.Announcement = AnnouncementContent{Subject: "Secret subject", Body: "Secret body",
		Button: &Button{Label: "Secret label", URL: "https://example.com/secret-link"}}

	res, err := n.Announce(context.Background(), in)
	if err != nil || res.Queued != 4 || res.Failed != 2 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	recs := buf.lines(t)
	if got := failedUserIDs(t, recs, fixedID); len(got) != 2 || !got[102] || !got[105] {
		t.Errorf("failed user ids = %v, want 102 and 105", got)
	}
	s := summaryLine(t, recs)
	if s["recipients"] != float64(6) || s["queued"] != float64(4) || s["failed"] != float64(2) || s["correlationId"] != fixedID {
		t.Errorf("summary = %v", s)
	}
	if _, stopped := s["stoppedBy"]; stopped {
		t.Errorf("summary blames a deadline for Pub/Sub's refusals: %v", s)
	}
	// The start line lists everyone, so an interrupted fan-out can be
	// reconstructed from the log.
	var startIDs []any
	for _, r := range recs {
		if r["msg"] == "Announcement publishing started" {
			startIDs, _ = r["userIds"].([]any)
		}
	}
	if len(startIDs) != 6 || startIDs[0] != float64(101) || startIDs[5] != float64(106) {
		t.Errorf("start line user ids = %v", startIDs)
	}
	assertNothingPrivate(t, buf.String())
}

func assertNothingPrivate(t *testing.T, out string) {
	t.Helper()
	for _, secret := range []string{"@example.com", "Secret", "secret-link", "unsubscribe", "Reader "} {
		if strings.Contains(out, secret) {
			t.Errorf("log contains %q:\n%s", secret, out)
		}
	}
}

func TestTheOtherNoticesLogAFailedPublishByUserID(t *testing.T) {
	boom := errors.New("topic gone")

	t.Run("competition.prop_added", func(t *testing.T) {
		pub := &Recording{FailFor: func(e Event) error {
			if e.RecipientID == 12 {
				return boom
			}
			return nil
		}}
		n := newTestNotifier(officePool(), pub)
		buf := jsonLogged(n)
		n.PropAdded(context.Background(), propNotice)
		recs := buf.lines(t)
		if got := failedUserIDs(t, recs, fixedID); len(got) != 1 || !got[12] {
			t.Errorf("failed user ids = %v, want 12", got)
		}
		assertNothingPrivate(t, buf.String())
	})

	t.Run("competition.member_added", func(t *testing.T) {
		n := newTestNotifier(&MemStore{}, &Recording{Err: boom})
		buf := jsonLogged(n)
		n.MemberAdded(context.Background(), memberNotice(true))
		recs := buf.lines(t)
		if got := failedUserIDs(t, recs, fixedID); len(got) != 1 || !got[7] {
			t.Errorf("failed user ids = %v, want 7", got)
		}
		assertNothingPrivate(t, buf.String())
	})

	t.Run("admin.manual_email", func(t *testing.T) {
		n := newTestNotifier(&MemStore{}, &Recording{Err: boom})
		buf := jsonLogged(n)
		_, err := n.ManualEmail(context.Background(), ManualEmailNotice{
			Email: "alice@example.com", Name: "Alice", Subject: "Secret subject", Body: "Secret body",
			SenderID: 1, TargetUserID: 11,
		})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
		recs := buf.lines(t)
		if len(recs) != 1 || recs[0]["targetUserId"] != float64(11) || recs[0]["eventId"] != EventID(fixedID, 11) {
			t.Errorf("log = %v", recs)
		}
		assertNothingPrivate(t, buf.String())
	})
}

func TestEventIDsAreDeterministicAndDistinctPerRecipient(t *testing.T) {
	const c1, c2 = "11111111-2222-4333-8444-555555555555", "66666666-7777-4888-9999-aaaaaaaaaaaa"
	id := EventID(c1, 7)
	if id != EventID(c1, 7) {
		t.Error("the same correlation id and user give different ids")
	}
	if id == EventID(c1, 8) || id == EventID(c2, 7) || EventID(c1, 17) == EventID("11111111-2222-4333-8444-5555555555551", 7) {
		t.Error("different pairs share an id")
	}
	// A standard version-5 UUID (checked against Python's uuid.uuid5 with
	// the same namespace and name).
	if id != "2f6e830e-6460-55d3-b27f-6cd52bd69a4f" {
		t.Errorf("EventID = %q", id)
	}
	if len(id) != 36 || id[14] != '5' || !strings.ContainsRune("89ab", rune(id[19])) {
		t.Errorf("not a v5 uuid: %q", id)
	}

	build := func() []Event {
		evs, err := testBuilder().AnnouncementEvents([]Recipient{alice, bob}, AnnouncementContent{Subject: "s", Body: "b"}, "")
		if err != nil {
			t.Fatal(err)
		}
		return evs
	}
	first, again := build(), build()
	for i, r := range []Recipient{alice, bob} {
		if first[i].EventID != EventID(fixedID, r.ID) || first[i].RecipientID != r.ID || again[i].EventID != first[i].EventID {
			t.Errorf("event %d: id %q, recipient %d; again %q", i, first[i].EventID, first[i].RecipientID, again[i].EventID)
		}
	}
	if first[0].EventID == first[1].EventID {
		t.Error("two recipients share an event id")
	}

	// The recipient id is never sent; the event id always is.
	raw, err := Marshal(first[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "recipient") || !strings.Contains(string(raw), `"event_id":"`+first[0].EventID+`"`) {
		t.Errorf("message = %s", raw)
	}
}

func TestPublishersFillInTheEventID(t *testing.T) {
	e := sampleEvent()
	e.RecipientID = 9

	rec := &Recording{}
	rec.Publish(context.Background(), e)
	got := rec.Events()[0]
	if got.EventID == "" || got.EventID != EventID(got.CorrelationID, 9) {
		t.Errorf("recorded event id = %q", got.EventID)
	}

	s := &fakeSink{}
	p, _ := publisherWith(s, "p", "t")
	buf := &syncBuffer{}
	p.log = slog.New(slog.NewJSONHandler(buf, nil))
	e.CorrelationID = "caller-supplied"
	if _, err := p.Publish(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	var body struct {
		EventID string `json:"event_id"`
	}
	if err := json.Unmarshal(s.bodies[0], &body); err != nil || body.EventID != EventID("caller-supplied", 9) {
		t.Errorf("event_id on the wire = %q, %v", body.EventID, err)
	}
	// The success line names the reader by id, so the log says who each
	// message was for.
	recs := buf.lines(t)
	if len(recs) != 1 || recs[0]["userId"] != float64(9) || recs[0]["eventId"] != body.EventID {
		t.Errorf("log = %v", recs)
	}
	if strings.Contains(buf.String(), "test@example.com") {
		t.Errorf("log carries the address: %s", buf.String())
	}
}

func TestFanOutTimeoutIsSizedToTheWorkAndCapped(t *testing.T) {
	budget := publishBudget()
	if budget != 31*time.Second {
		t.Errorf("publishBudget = %v, want three ten-second attempts and their backoff", budget)
	}
	for _, tc := range []struct {
		events, width int
		want          time.Duration
	}{
		{0, 8, budget},
		{1, 8, budget},
		{8, 8, budget},
		{9, 8, 2 * budget},
		{24, 8, 3 * budget},
		{25, 8, maxFanOutTime},
		{100000, 8, maxFanOutTime},
		{3, 1, 3 * budget},
		{4, 1, maxFanOutTime},
		{1, 0, budget},
	} {
		if got := fanOutTimeout(tc.events, tc.width); got != tc.want {
			t.Errorf("fanOutTimeout(%d, %d) = %v, want %v", tc.events, tc.width, got, tc.want)
		}
	}
}

func TestAnnounceCountsAreUnchangedForAnOrdinarySend(t *testing.T) {
	pub := &ctxPublisher{concurrent: true}
	res, err := newTestNotifier(crowd(30), pub).Announce(context.Background(), announceInput(false))
	if err != nil || res != (AnnounceResult{Recipients: 30, Queued: 30, Failed: 0, CorrelationID: fixedID}) {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	seen := map[string]bool{}
	for _, e := range pub.published() {
		if seen[e.EventID] || e.EventID != EventID(fixedID, e.RecipientID) {
			t.Errorf("event id %q for user %d", e.EventID, e.RecipientID)
		}
		seen[e.EventID] = true
	}
}
