package notify

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
)

// fakeSink stands in for Pub/Sub: it records the message body, which is all
// the real message has (no attributes, no ordering key).
type fakeSink struct {
	mu     sync.Mutex
	bodies [][]byte
	err    error
	closed bool
}

func (f *fakeSink) publish(_ context.Context, data []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	f.bodies = append(f.bodies, data)
	return "msg-123", nil
}
func (f *fakeSink) close() error { f.closed = true; return nil }

func publisherWith(fs *fakeSink, project, topic string) (*PubSubPublisher, *int) {
	p := NewPublisher(project, topic, quietLog())
	built := 0
	p.newSink = func(_ context.Context, pr, tp string) (sink, error) {
		built++
		return fs, nil
	}
	return p, &built
}

func sampleEvent() Event {
	return Event{EventType: "test.notification", Source: Source, Timestamp: "2026-04-07T00:00:00.000Z",
		Notify: []Target{{Email: "test@example.com", Name: "Test"}}, Data: map[string]string{"message": "hello"}}
}

func TestPublishesTheEventJSONAsTheMessageBody(t *testing.T) {
	s := &fakeSink{}
	p, built := publisherWith(s, "test-project", "test-topic")
	id, err := p.Publish(context.Background(), sampleEvent())
	if err != nil || id != "msg-123" {
		t.Fatalf("Publish = %q, %v", id, err)
	}
	p.Publish(context.Background(), sampleEvent())
	if *built != 1 {
		t.Errorf("client built %d times, want lazily once", *built)
	}
	var m map[string]any
	if err := json.Unmarshal(s.bodies[0], &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"event_type", "source", "timestamp", "correlation_id", "notify", "data"} {
		if _, ok := m[k]; !ok {
			t.Errorf("body lacks %s: %s", k, s.bodies[0])
		}
	}
	if _, ok := m["notify_link"]; ok {
		t.Error("an unset notify_link must be absent, not empty")
	}
}

func TestMintsACorrelationIDOnlyWhenTheCallerGaveNone(t *testing.T) {
	s := &fakeSink{}
	p, _ := publisherWith(s, "p", "t")
	p.Publish(context.Background(), sampleEvent())
	e := sampleEvent()
	e.CorrelationID = "caller-supplied"
	p.Publish(context.Background(), e)

	var a, b struct {
		C string `json:"correlation_id"`
	}
	json.Unmarshal(s.bodies[0], &a)
	json.Unmarshal(s.bodies[1], &b)
	if len(a.C) != 36 || strings.Contains(a.C, "undefined") {
		t.Errorf("minted id = %q, want a uuid", a.C)
	}
	if b.C != "caller-supplied" {
		t.Errorf("kept id = %q", b.C)
	}
}

func TestUnconfiguredPubSubFailsAtPublishTimeLikeTheOldApp(t *testing.T) {
	for _, tc := range []struct{ project, topic, name string }{
		{"", "t", "GCP_PROJECT_ID"},
		{"", "", "GCP_PROJECT_ID"}, // the project is checked first
		{"p", "", "PUBSUB_TOPIC"},
	} {
		s := &fakeSink{}
		p, built := publisherWith(s, tc.project, tc.topic)
		_, err := p.Publish(context.Background(), sampleEvent())
		want := "Missing required environment variable: " + tc.name
		if err == nil || err.Error() != want {
			t.Errorf("(%q,%q) err = %v, want %q", tc.project, tc.topic, err, want)
		}
		var mc ErrMissingConfig
		if !errors.As(err, &mc) || mc.Name != tc.name {
			t.Errorf("err is not ErrMissingConfig{%s}", tc.name)
		}
		if *built != 0 || len(s.bodies) != 0 {
			t.Error("an unconfigured publisher must not build a client or publish")
		}
	}
}

func TestPublishFailureIsReturnedWrapped(t *testing.T) {
	boom := errors.New("topic gone")
	p, _ := publisherWith(&fakeSink{err: boom}, "p", "t")
	if _, err := p.Publish(context.Background(), sampleEvent()); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestClientCreationFailureIsRetriedNextTime(t *testing.T) {
	p := NewPublisher("p", "t", quietLog())
	calls := 0
	p.newSink = func(context.Context, string, string) (sink, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("no credentials")
		}
		return &fakeSink{}, nil
	}
	if _, err := p.Publish(context.Background(), sampleEvent()); err == nil {
		t.Fatal("want an error")
	}
	if _, err := p.Publish(context.Background(), sampleEvent()); err != nil {
		t.Fatalf("second try: %v", err)
	}
}

func TestCloseReleasesTheClient(t *testing.T) {
	s := &fakeSink{}
	p, _ := publisherWith(s, "p", "t")
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p.Publish(context.Background(), sampleEvent())
	if err := p.Close(); err != nil || !s.closed {
		t.Fatalf("Close = %v, closed = %v", err, s.closed)
	}
}

func TestMarshalDoesNotEscapeHTML(t *testing.T) {
	e := sampleEvent()
	e.Data = map[string]string{"body": "a <b> & c"}
	got, _ := Marshal(e)
	if !strings.Contains(string(got), `"body":"a <b> & c"`) {
		t.Errorf("html escaped: %s", got)
	}
}

func TestPublishAllIsAllSettled(t *testing.T) {
	rec := &Recording{FailFor: func(e Event) error {
		if e.Notify[0].Email == "bob@example.com" {
			return errors.New("topic gone")
		}
		return nil
	}}
	evs, _ := testBuilder().PropAdded([]Recipient{alice, bob, {ID: 13, Email: "carol@example.com", Name: "C"}}, PropAddedInput{CompetitionID: 1, PropID: 2}, "")
	res := PublishAll(context.Background(), rec, quietLog(), evs)
	if res.Queued != 2 || len(res.Failed) != 1 {
		t.Fatalf("result = %+v", res)
	}
	got := rec.Events()
	if len(got) != 2 || got[0].Notify[0].Email != "alice@example.com" || got[1].Notify[0].Email != "carol@example.com" {
		t.Errorf("the others must still go, in order: %+v", got)
	}
}

func TestPublishAllConcurrentKeepsEveryResult(t *testing.T) {
	s := &fakeSink{}
	p, _ := publisherWith(s, "p", "t")
	var evs []Event
	for i := 0; i < 40; i++ {
		evs = append(evs, sampleEvent())
	}
	res := PublishAll(context.Background(), p, quietLog(), evs)
	if res.Queued != 40 || len(res.Failed) != 0 || len(s.bodies) != 40 {
		t.Fatalf("result = %+v, bodies = %d", res, len(s.bodies))
	}
}
