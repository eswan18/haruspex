package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/oauth2/google"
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
	CorrelationID string `json:"correlation_id"`
	// EventID names this one event: EventID(CorrelationID, RecipientID), so
	// the same action's mail to the same reader always has the same id, and a
	// second copy (a publish retried after its answer was lost, or a
	// redelivery) can be recognised as one.
	// Always present on the wire: a publisher fills it in when it is empty.
	// comms on main does not read it (its BaseEvent is a TypeScript
	// interface over JSON.parse, so an unknown member is ignored, not
	// refused); see DECISIONS.md, 82.
	EventID string   `json:"event_id,omitempty"`
	Notify  []Target `json:"notify"`
	// RecipientID is the user the event is for, 0 when there is none. It is
	// never sent: it is here so a failed publish can be logged by user id
	// rather than by address.
	RecipientID int64 `json:"-"`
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

// eventIDNamespace is the namespace of EventID's name-based UUIDs. It was
// minted once at random and must never change: changing it changes every id,
// and a dedupe on ids would then let a repeat through.
var eventIDNamespace = [16]byte{
	0x34, 0x8a, 0xaf, 0x8b, 0x55, 0x9f, 0x43, 0x7b,
	0xa8, 0x03, 0x0c, 0xeb, 0x62, 0x55, 0xb6, 0xfc,
}

// EventID is the id of the event for one recipient of one action: a
// version-5 (name-based, SHA-1) UUID of the correlation id and the user id.
// The same pair always gives the same id and different pairs give different
// ids, so it is a key a consumer can deduplicate on. Neither input can be
// read off it. userID is 0 for an event with no user behind it.
func EventID(correlationID string, userID int64) string {
	h := sha1.New()
	h.Write(eventIDNamespace[:])
	h.Write([]byte(correlationID + "/" + strconv.FormatInt(userID, 10)))
	var b [16]byte
	copy(b[:], h.Sum(nil))
	b[6] = b[6]&0x0f | 0x50
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// stamp gives an event the ids every event on the wire carries: a correlation
// id when it has none, then its event id.
func stamp(e Event) Event {
	if e.CorrelationID == "" {
		e.CorrelationID = NewCorrelationID()
	}
	if e.EventID == "" {
		e.EventID = EventID(e.CorrelationID, e.RecipientID)
	}
	return e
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
	// id is given one first, and then an event id if it has none.
	Publish(ctx context.Context, e Event) (messageID string, err error)
}

// BatchResult is what PublishAll reports: all-settled semantics, so one
// failure never stops the rest.
type BatchResult struct {
	Queued int
	Failed []error
}

// publishWidth is how many publishes PublishAll runs at once for a publisher
// that allows it.
const publishWidth = 8

// widthFor is how many publishes PublishAll will run at once through p.
func widthFor(p Publisher) int {
	if c, ok := p.(interface{ Concurrent() bool }); ok && c.Concurrent() {
		return publishWidth
	}
	return 1
}

// PublishAll publishes every event and reports how many were queued and which
// failed, never stopping early (Promise.allSettled). Each failure is logged
// with the event type, the correlation id, the event id and the recipient's
// user id, never the address or the body, so the log says exactly who was
// missed. A cancelled context fails the remaining publishes like any other
// error; an event not yet started when it is cancelled is not attempted, and
// fails with the context's cause.
func PublishAll(ctx context.Context, p Publisher, log *slog.Logger, events []Event) BatchResult {
	errs := make([]error, len(events))
	publishOne := func(i int) {
		if ctx.Err() != nil {
			errs[i] = context.Cause(ctx)
			return
		}
		if _, err := p.Publish(ctx, events[i]); err != nil {
			errs[i] = err
		}
	}
	if width := widthFor(p); width > 1 && len(events) > 1 {
		var wg sync.WaitGroup
		sem := make(chan struct{}, width)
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
			e := events[i]
			eventID := e.EventID
			if eventID == "" && e.CorrelationID != "" {
				// As it would have gone out: the publisher fills it in so.
				eventID = EventID(e.CorrelationID, e.RecipientID)
			}
			log.ErrorContext(ctx, "Failed to publish "+string(e.EventType)+" event",
				"error", err, "correlationId", e.CorrelationID,
				"eventId", eventID, "userId", e.RecipientID)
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
	e = stamp(e)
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
	// The old line, minus nothing: ids and types only, never the body. The
	// event id and user id ride along as attributes, so the reader each
	// message is for can be told from the log (and so who an interrupted
	// fan-out missed: its start line lists every user id).
	p.log.InfoContext(ctx, fmt.Sprintf("Published event %s (message %s, correlation_id %s)",
		e.EventType, id, e.CorrelationID), "eventId", e.EventID, "userId", e.RecipientID)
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

// Close releases the Pub/Sub client, if one was ever created. Every publish
// has already been answered by then: there is no queue to flush.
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

// newPubSubSink is the real sink: Pub/Sub's REST API over plain HTTPS.
//
// Publishing is one authenticated POST, so this does not use Google's Pub/Sub
// client library. That library is built on gRPC and brings in the generated
// client for every Google API: about 850 MB of module source and 330 MB of
// compiled output that every image build had to download before it could
// compile a line of this server, for the sake of this one request.
//
// Credentials are ambient, as before: workload identity in the cluster,
// application default credentials on a developer's machine. With
// PUBSUB_EMULATOR_HOST set, as the client library honoured, requests go to
// the emulator over plain HTTP with no credentials.
func newPubSubSink(ctx context.Context, projectID, topic string) (sink, error) {
	client := pubSubHTTPClient()
	if host := os.Getenv("PUBSUB_EMULATOR_HOST"); host != "" {
		return newHTTPSink(client, "http://"+host, nil, projectID, topic), nil
	}
	// ctx is already detached from the request (sinkFor): the token source
	// refreshes with it for as long as the process runs.
	source, err := google.DefaultTokenSource(ctx, pubSubScope)
	if err != nil {
		return nil, fmt.Errorf("finding Google credentials: %w", err)
	}
	token := func() (string, error) {
		t, err := source.Token()
		if err != nil {
			return "", err
		}
		return t.AccessToken, nil
	}
	return newHTTPSink(client, pubSubEndpoint, token, projectID, topic), nil
}

// pubSubHTTPClient is the client the real sink publishes with: one attempt
// is bounded by publishAttemptTimeout, and a redirect is not followed. Go's
// client re-sends a POST's body on a 307 or 308, and its Authorization
// header too when the new host is the same or a subdomain; Pub/Sub has no
// reason to redirect a publish. The redirect itself comes back as the
// answer, so it fails the publish as a refusal (not retried) whose message
// names the status.
func pubSubHTTPClient() *http.Client {
	return &http.Client{
		Timeout: publishAttemptTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

const (
	pubSubEndpoint = "https://pubsub.googleapis.com"
	pubSubScope    = "https://www.googleapis.com/auth/pubsub"

	// publishAttempts is how many times one publish is tried. Only failures
	// that say nothing about the message are retried (no answer, 429, 5xx);
	// a refusal is final. A retry after an answer that was lost on the way
	// back can publish the same event twice, which the client library could
	// do as well, and comms would then send the mail twice.
	publishAttempts = 3
	// publishAttemptTimeout bounds one attempt. The caller's context bounds
	// the whole publish.
	publishAttemptTimeout = 10 * time.Second
	// maxPublishResponse is far more than a message id or an error needs.
	maxPublishResponse = 64 << 10
)

// publishBackoff is the wait before the second and third attempts. A var so
// tests need not wait for it.
var publishBackoff = []time.Duration{200 * time.Millisecond, 800 * time.Millisecond}

type httpSink struct {
	client *http.Client
	url    string
	// token returns the bearer token for a request; nil sends none (the
	// emulator).
	token func() (string, error)
}

func newHTTPSink(client *http.Client, endpoint string, token func() (string, error), projectID, topic string) *httpSink {
	return &httpSink{
		client: client,
		url: endpoint + "/v1/projects/" + url.PathEscape(projectID) +
			"/topics/" + url.PathEscape(topic) + ":publish",
		token: token,
	}
}

// publish sends data as the message body with no attributes and no ordering
// key, and returns the server's message id.
func (s *httpSink) publish(ctx context.Context, data []byte) (string, error) {
	// encoding/json writes a []byte as standard base64, which is what the
	// API's `data` field is.
	body, err := json.Marshal(struct {
		Messages []pubSubMessage `json:"messages"`
	}{[]pubSubMessage{{Data: data}}})
	if err != nil {
		return "", fmt.Errorf("encoding the publish request: %w", err)
	}

	var last error
	for attempt := 0; attempt < publishAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(publishBackoff[attempt-1]):
			}
		}
		id, retry, err := s.attempt(ctx, body)
		if err == nil {
			return id, nil
		}
		last = err
		if !retry || ctx.Err() != nil {
			break
		}
	}
	return "", last
}

type pubSubMessage struct {
	Data []byte `json:"data"`
}

// attempt makes one request. retry says whether the failure is one a second
// try could get past.
func (s *httpSink) attempt(ctx context.Context, body []byte) (id string, retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return "", false, fmt.Errorf("building the publish request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if s.token != nil {
		token, err := s.token()
		if err != nil {
			// Usually the metadata server or the credentials themselves:
			// worth another try, and never the token's text.
			return "", true, fmt.Errorf("getting a Google access token: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		// *url.Error names the URL, which holds the project and topic and
		// no credential.
		return "", true, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxPublishResponse))
	if err != nil {
		return "", true, fmt.Errorf("reading Pub/Sub's answer: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		retry := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return "", retry, fmt.Errorf("Pub/Sub answered %d: %s", resp.StatusCode, pubSubErrorMessage(raw))
	}
	var answer struct {
		MessageIDs []string `json:"messageIds"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil || len(answer.MessageIDs) != 1 || answer.MessageIDs[0] == "" {
		// Accepted, but with no id to report. Not retried: the message may
		// well have been published.
		return "", false, errors.New("Pub/Sub accepted the publish but returned no message id")
	}
	return answer.MessageIDs[0], false, nil
}

// pubSubErrorMessage is the API's own explanation of a refusal
// ({"error":{"message":...}}), or a short stand-in when the body is not that.
// It is the server's text about the request, never a credential.
func pubSubErrorMessage(raw []byte) string {
	var body struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &body); err == nil && body.Error.Message != "" {
		if body.Error.Status != "" {
			return body.Error.Status + ": " + body.Error.Message
		}
		return body.Error.Message
	}
	return "no explanation given"
}

func (s *httpSink) close() error {
	s.client.CloseIdleConnections()
	return nil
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
// and an event id for an event without them, so what is recorded is what
// would be sent.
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
	e = stamp(e)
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
