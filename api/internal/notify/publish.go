package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"cloud.google.com/go/pubsub/v2"
)

// Source is the event's `source`. comms picks the From address by it, so it
// is not a label: production has always sent "haruspex" (some old test
// fixtures say "forecasting"; they were wrong).
const Source = "haruspex"

// Target is one entry of an event's `notify` array. Haruspex always sends
// exactly one, because comms nacks a whole message when any one send fails
// and a multi-recipient event would re-mail the earlier targets on
// redelivery.
type Target struct {
	Email string `json:"email"`
	Name  string `json:"name"`
	// UnsubscribeURL is the footer's visible link; it only ASKS, because
	// scanners follow links. UnsubscribePostURL is what a mail client's own
	// unsubscribe button POSTs to (RFC 8058) and it ACTS; comms turns it into
	// the List-Unsubscribe header and never prints it. Both are absent on
	// mail that cannot be turned off.
	UnsubscribeURL     string `json:"unsubscribe_url,omitempty"`
	UnsubscribePostURL string `json:"unsubscribe_post_url,omitempty"`
}

// Event is comms's BaseEvent envelope. The Pub/Sub message is exactly its
// JSON: no attributes, no ordering key.
type Event struct {
	EventType Type   `json:"event_type"`
	Source    string `json:"source"`
	// Timestamp is the build time as an ISO-8601 UTC string with
	// milliseconds, the format of JavaScript's toISOString().
	Timestamp string `json:"timestamp"`
	// CorrelationID ties the event to the action that caused it; comms logs
	// it beside the Resend id. Always present on the wire: a publisher mints
	// one when the event has none.
	CorrelationID string   `json:"correlation_id"`
	Notify        []Target `json:"notify"`
	// NotifyLink is the email's button. ManageLink is the footer's "Manage
	// notifications", set only for mail the reader can turn off.
	NotifyLink string `json:"notify_link,omitempty"`
	ManageLink string `json:"manage_link,omitempty"`
	// Data is per event type; the builders in events.go use structs so the
	// key order is fixed.
	Data any `json:"data"`
}

// Marshal encodes an event exactly as it goes into the Pub/Sub message. HTML
// characters are not escaped, as JSON.stringify does not escape them. (Go
// still writes U+2028/U+2029 as escapes, which decode to the same string.)
func Marshal(e Event) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(e); err != nil {
		return nil, fmt.Errorf("encoding %s event: %w", e.EventType, err)
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// NewCorrelationID returns a random version-4 UUID, the shape the old code
// minted with randomUUID().
func NewCorrelationID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand does not fail on supported platforms; a fixed fallback
		// would be worse than stopping.
		panic("notify: no randomness: " + err.Error())
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Publisher puts one event on the topic.
//
// The two calling styles the old code has are built on it:
//
//   - REPORT: the caller looks at the error. The one-to-one email does
//     (a failed publish makes the admin's action fail), and the
//     announcement counts failures (PublishAll).
//   - SWALLOW: the caller logs and carries on, because the thing that
//     triggered the mail has already happened and must stand: adding a
//     member and creating a prop (BestEffort, and the Notifier methods).
type Publisher interface {
	// Publish returns the Pub/Sub message id. An event with no correlation
	// id is given one first.
	Publish(ctx context.Context, e Event) (messageID string, err error)
}

// BatchResult is what PublishAll reports: all-settled semantics, so one
// failure never stops the rest.
type BatchResult struct {
	Queued int
	Failed []error
}

// PublishAll publishes every event and reports how many were queued and which
// failed, never stopping early (Promise.allSettled). Failures are logged
// with the event type and correlation id, never the body. A cancelled
// context fails the remaining publishes like any other error.
func PublishAll(ctx context.Context, p Publisher, log *slog.Logger, events []Event) BatchResult {
	errs := make([]error, len(events))
	publishOne := func(i int) {
		if _, err := p.Publish(ctx, events[i]); err != nil {
			errs[i] = err
		}
	}
	if c, ok := p.(interface{ Concurrent() bool }); ok && c.Concurrent() && len(events) > 1 {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8)
		for i := range events {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				publishOne(i)
			}()
		}
		wg.Wait()
	} else {
		for i := range events {
			publishOne(i)
		}
	}
	var res BatchResult
	for i, err := range errs {
		if err == nil {
			res.Queued++
			continue
		}
		res.Failed = append(res.Failed, err)
		if log != nil {
			log.ErrorContext(ctx, "Failed to publish "+string(events[i].EventType)+" event",
				"error", err, "correlationId", events[i].CorrelationID)
		}
	}
	return res
}

// ErrNoneQueued is the announcement's "Failed to queue the announcement"
// case: there were recipients and not one event got out.
var ErrNoneQueued = errors.New("no event could be queued")

// ErrMissingConfig is returned by an unconfigured publisher (see
// NewPublisher). Its text is the old one, "Missing required environment
// variable: GCP_PROJECT_ID".
type ErrMissingConfig struct{ Name string }

func (e ErrMissingConfig) Error() string {
	return "Missing required environment variable: " + e.Name
}

// sink is the one call to Pub/Sub, so tests need no network.
type sink interface {
	publish(ctx context.Context, data []byte) (string, error)
	close() error
}

// PubSubPublisher is the real Publisher.
//
// Not being configured is not a startup error and there is no stub, exactly
// as in the old app: with GCP_PROJECT_ID or PUBSUB_TOPIC empty every Publish
// fails with ErrMissingConfig (the project is checked first), so in local
// development adding members and creating props work and log an error,
// while the one-to-one email reports failure. The client is built lazily on
// the first publish and credentials are ambient (workload identity).
type PubSubPublisher struct {
	projectID, topic string
	log              *slog.Logger

	mu      sync.Mutex
	sink    sink
	newSink func(ctx context.Context, projectID, topic string) (sink, error)
}

// NewPublisher returns the Pub/Sub publisher for the given project and topic
// (config.GCPProjectID, config.PubSubTopic). log may be nil.
func NewPublisher(projectID, topic string, log *slog.Logger) *PubSubPublisher {
	if log == nil {
		log = slog.Default()
	}
	return &PubSubPublisher{projectID: projectID, topic: topic, log: log, newSink: newPubSubSink}
}

// Concurrent says PublishAll may publish several events at once.
func (p *PubSubPublisher) Concurrent() bool { return true }

// Publish implements Publisher.
func (p *PubSubPublisher) Publish(ctx context.Context, e Event) (string, error) {
	if p.projectID == "" {
		return "", ErrMissingConfig{"GCP_PROJECT_ID"}
	}
	if p.topic == "" {
		return "", ErrMissingConfig{"PUBSUB_TOPIC"}
	}
	if e.CorrelationID == "" {
		e.CorrelationID = NewCorrelationID()
	}
	data, err := Marshal(e)
	if err != nil {
		return "", err
	}
	s, err := p.sinkFor(ctx)
	if err != nil {
		return "", err
	}
	id, err := s.publish(ctx, data)
	if err != nil {
		return "", fmt.Errorf("publishing %s event: %w", e.EventType, err)
	}
	// The old line, minus nothing: ids and types only, never the body.
	p.log.InfoContext(ctx, fmt.Sprintf("Published event %s (message %s, correlation_id %s)",
		e.EventType, id, e.CorrelationID))
	return id, nil
}

func (p *PubSubPublisher) sinkFor(ctx context.Context) (sink, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sink != nil {
		return p.sink, nil
	}
	// The client outlives this request, so it must not be tied to ctx.
	s, err := p.newSink(context.WithoutCancel(ctx), p.projectID, p.topic)
	if err != nil {
		return nil, fmt.Errorf("creating the Pub/Sub client: %w", err)
	}
	p.sink = s
	return s, nil
}

// Close flushes and releases the Pub/Sub client, if one was ever created.
func (p *PubSubPublisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sink == nil {
		return nil
	}
	err := p.sink.close()
	p.sink = nil
	return err
}

type pubSubSink struct {
	client    *pubsub.Client
	publisher *pubsub.Publisher
}

func newPubSubSink(ctx context.Context, projectID, topic string) (sink, error) {
	c, err := pubsub.NewClient(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return &pubSubSink{client: c, publisher: c.Publisher(topic)}, nil
}

// publish sends data as the message body with no attributes and no ordering
// key, and waits for the server's message id.
func (s *pubSubSink) publish(ctx context.Context, data []byte) (string, error) {
	return s.publisher.Publish(ctx, &pubsub.Message{Data: data}).Get(ctx)
}

func (s *pubSubSink) close() error {
	s.publisher.Stop()
	return s.client.Close()
}

// Recording is a Publisher that keeps what it was given, for tests (here and
// in other packages). Set Err or FailFor to make publishes fail.
type Recording struct {
	mu     sync.Mutex
	events []Event

	// Err, when set, fails every publish and records nothing.
	Err error
	// FailFor, when set, is asked per event; a non-nil answer fails that one.
	FailFor func(Event) error
}

var _ Publisher = (*Recording)(nil)

// Publish implements Publisher. Like the real one it mints a correlation id
// for an event without one, so what is recorded is what would be sent.
func (r *Recording) Publish(_ context.Context, e Event) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Err != nil {
		return "", r.Err
	}
	if r.FailFor != nil {
		if err := r.FailFor(e); err != nil {
			return "", err
		}
	}
	if e.CorrelationID == "" {
		e.CorrelationID = NewCorrelationID()
	}
	r.events = append(r.events, e)
	return fmt.Sprintf("msg-%d", len(r.events)), nil
}

// Events returns a copy of the recorded events, in publish order.
func (r *Recording) Events() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Event(nil), r.events...)
}

// Reset forgets what was recorded.
func (r *Recording) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = nil
}
