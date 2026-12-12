package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Notifier is what ops calls. It offers the two calling styles the old code
// has, and they are not interchangeable:
//
// SWALLOW (MemberAdded, PropAdded): no error result, by design. The member
// is already added and the prop already stands; a mail that cannot go out is
// logged and nothing else happens. Everything that can go wrong (the
// preference lookup, the audience query, a missing JWT secret, a failed
// publish) is swallowed, one recipient at a time. The old code was
// fire-and-forget (the promise was not awaited); here the methods are
// synchronous and the caller decides whether to run them in a goroutine. If
// it does, it must pass a context that outlives the request
// (context.WithoutCancel(ctx)).
//
// REPORT (ManualEmail, Announce): the error is the caller's to turn into the
// admin's refusal message ("Failed to send email", "Failed to queue the
// announcement", "Failed to send the announcement").
//
// Nothing here logs a subject, a body, an address or a token. A failed
// publish is logged with the recipient's user id and the event's ids.
type Notifier struct {
	Store     Store
	Prefs     *Preferences
	Publisher Publisher
	Builder   *Builder
	Log       *slog.Logger

	// running is the announcement fan-outs in progress, for Drain.
	running fanOuts
	// fanOutTimeout replaces the package's fanOutTimeout; tests set it.
	fanOutTimeout func(events, width int) time.Duration
}

// NewNotifier wires a Notifier. log may be nil.
func NewNotifier(store Store, pub Publisher, b *Builder, log *slog.Logger) *Notifier {
	if log == nil {
		log = slog.Default()
	}
	return &Notifier{Store: store, Prefs: NewPreferences(store), Publisher: pub, Builder: b, Log: log}
}

// MemberAddedNotice is what ops knows after adding a member.
type MemberAddedNotice struct {
	Competition struct {
		ID      int64
		Name    string
		Private bool
	}
	// Added is the user who was added (active, with their address and name).
	Added Recipient
}

// MemberAdded mails the added user, SWALLOW style. It sends only for a
// private competition and only when the user has not turned
// competition.member_added off; an opted-out user is still added, they just
// hear nothing.
//
// Deviation from the old code, which read the preference in the same
// transaction as the insert and so could fail the add: here a failed
// preference lookup after the commit is logged and the mail skipped. The old
// code also failed the add (Q6) when JWT_SECRET was unset; here that too is
// logged.
func (n *Notifier) MemberAdded(ctx context.Context, in MemberAddedNotice) {
	if !in.Competition.Private {
		return
	}
	logAttrs := []any{"competitionId", in.Competition.ID, "userId", in.Added.ID}
	wants, err := n.Prefs.Enabled(ctx, in.Added.ID, MemberAdded)
	if err != nil {
		n.Log.ErrorContext(ctx, "Failed to read the member_added preference", append(logAttrs, "error", err)...)
		return
	}
	if !wants {
		return
	}
	ev, err := n.Builder.MemberAdded(MemberAddedInput{
		Recipient: in.Added, CompetitionID: in.Competition.ID, CompetitionName: in.Competition.Name,
	})
	if err != nil {
		n.Log.ErrorContext(ctx, "Failed to publish competition.member_added event", append(logAttrs, "error", err)...)
		return
	}
	if _, err := n.Publisher.Publish(ctx, ev); err != nil {
		n.Log.ErrorContext(ctx, "Failed to publish competition.member_added event", append(logAttrs,
			"error", err, "correlationId", ev.CorrelationID, "eventId", ev.EventID)...)
	}
}

// PropAddedNotice is what ops knows after committing a prop. ops decides
// whether to call at all: the prop has a competition, notify_members is true
// and the competition's new-prop audience is "members" (private, scheduled by
// prop).
type PropAddedNotice struct {
	AuthorID int64
	PropAddedInput
}

// PropAdded mails everyone in the competition about the new prop, SWALLOW
// style: it never fails and never panics. The audience (members bar the
// author, active, not opted out, by user id) is read as the author. One event
// per recipient, all sharing one correlation id; each failed publish is
// logged with the recipient's user id and the others still go. Ends with an
// info line carrying the counts.
//
// It runs on the context ops.Service.after gives it, which is already
// detached from the request and has its own ten-second limit.
func (n *Notifier) PropAdded(ctx context.Context, in PropAddedNotice) {
	correlationID := n.Builder.NewCorrelation()
	logAttrs := []any{"correlationId", correlationID, "competitionId", in.CompetitionID, "propId", in.PropID, "audience", "members"}

	recipients, err := n.Store.PropAddedAudience(ctx, in.AuthorID, in.CompetitionID)
	if err != nil {
		n.Log.ErrorContext(ctx, "Failed to resolve new-prop audience", append(logAttrs, "error", err)...)
		return
	}
	events, err := n.Builder.PropAdded(recipients, in.PropAddedInput, correlationID)
	if err != nil {
		n.Log.ErrorContext(ctx, "Failed to publish competition.prop_added event", append(logAttrs, "error", err)...)
		return
	}
	res := PublishAll(ctx, n.Publisher, n.Log, events)
	n.Log.InfoContext(ctx, "New prop announced",
		append(logAttrs, "recipients", len(recipients), "queued", res.Queued, "failed", len(res.Failed))...)
}

// ManualEmailNotice is the one-to-one email. Validation (non-empty,
// lengths, recipient exists, has an address) is the caller's; it is not
// checked here.
type ManualEmailNotice struct {
	Email, Name, Subject, Body string
	SenderID, TargetUserID     int64
}

// ManualEmail queues the one-to-one email, REPORT style: a failed publish is
// returned (wrapped) and the admin's action fails. It returns the correlation
// id, which is also logged with lengths only.
func (n *Notifier) ManualEmail(ctx context.Context, in ManualEmailNotice) (correlationID string, err error) {
	ev := n.Builder.ManualEmail(ManualEmailInput{
		RecipientID: in.TargetUserID, Email: in.Email, Name: in.Name, Subject: in.Subject, Body: in.Body,
	})
	if _, err := n.Publisher.Publish(ctx, ev); err != nil {
		n.Log.ErrorContext(ctx, "Failed to queue manual email", "error", err,
			"senderId", in.SenderID, "targetUserId", in.TargetUserID, "correlationId", ev.CorrelationID,
			"eventId", ev.EventID)
		return ev.CorrelationID, fmt.Errorf("queueing manual email: %w", err)
	}
	n.Log.InfoContext(ctx, "Manual email queued", "correlationId", ev.CorrelationID, "eventId", ev.EventID,
		"senderId", in.SenderID, "targetUserId", in.TargetUserID,
		"subjectLength", JSLen(in.Subject), "bodyLength", JSLen(in.Body))
	return ev.CorrelationID, nil
}

// ErrNoTestAddress is the announcement test with an admin who has no address.
// The old message was "You have no email address on file to send a test to".
var ErrNoTestAddress = errors.New("the sender has no email address on file")

// AnnounceInput is one announcement send.
type AnnounceInput struct {
	// Admin is the sender. Their id scopes the audience read; their address
	// is the recipient of a test.
	Admin        Recipient
	Announcement AnnouncementContent
	// Test sends only to Admin, whatever their own preference says, with the
	// same event (unsubscribe link and all) so what they see is what everyone
	// will get.
	Test bool
}

// AnnounceResult is how an announcement went. Success means queued, not
// delivered.
type AnnounceResult struct {
	Recipients    int
	Queued        int
	Failed        int
	CorrelationID string
}

// Announce sends an announcement, REPORT style with all-settled counting: a
// failed publish is counted and logged and the rest still go. The returned
// error is nil when at least one event was queued or there was nobody to send
// to (success {0, 0}); ErrNoneQueued when there were recipients and none got
// out; ErrNoTestAddress for a test with no address; any other error is a
// failure to resolve the audience or build the events.
//
// One correlation id for the whole send; one event per recipient, each with
// its own event id.
//
// The publishing runs to the end even if ctx is cancelled or its deadline
// passes first (startFanOut): it is bounded by a deadline of its own sized to
// the audience, and by Drain at shutdown. Announce waits for it either way,
// so the counts are always the final ones. The log says who was missed: a
// start line with every recipient's user id, one error line per failed
// publish with its user id, and a summary line with the counts. None carries
// an address, a subject or a body.
func (n *Notifier) Announce(ctx context.Context, in AnnounceInput) (AnnounceResult, error) {
	res := AnnounceResult{CorrelationID: n.Builder.NewCorrelation()}
	logAttrs := []any{"correlationId", res.CorrelationID, "senderId", in.Admin.ID, "test", in.Test}

	var recipients []Recipient
	if in.Test {
		if TrimJS(in.Admin.Email) == "" {
			return res, ErrNoTestAddress
		}
		recipients = []Recipient{in.Admin}
	} else {
		var err error
		recipients, err = n.Store.AnnouncementAudience(ctx, in.Admin.ID)
		if err != nil {
			n.Log.ErrorContext(ctx, "Failed to send announcement", append(logAttrs, "error", err)...)
			return res, fmt.Errorf("resolving the announcement audience: %w", err)
		}
	}
	res.Recipients = len(recipients)

	events, err := n.Builder.AnnouncementEvents(recipients, in.Announcement, res.CorrelationID)
	if err != nil {
		n.Log.ErrorContext(ctx, "Failed to send announcement", append(logAttrs, "error", err)...)
		return res, fmt.Errorf("building announcement events: %w", err)
	}
	summary := append([]any(nil), logAttrs...)
	if len(events) > 0 {
		fctx, limit, finish := n.startFanOut(ctx, len(events))
		// finish runs after the summary line below, so Drain does not return
		// before it is written.
		defer finish()
		userIDs := make([]int64, len(events))
		for i, e := range events {
			userIDs[i] = e.RecipientID
		}
		n.Log.InfoContext(ctx, "Announcement publishing started", append(logAttrs,
			"recipients", res.Recipients, "userIds", userIDs, "deadline", limit.String())...)

		batch := PublishAll(fctx, n.Publisher, n.Log, events)
		res.Queued, res.Failed = batch.Queued, len(batch.Failed)
		if fctx.Err() != nil && res.Failed > 0 {
			// The fan-out's deadline or the shutdown, not Pub/Sub, ended
			// some of them.
			summary = append(summary, "stoppedBy", context.Cause(fctx).Error())
		}
	}

	level := slog.LevelInfo
	if res.Failed > 0 {
		level = slog.LevelWarn
	}
	n.Log.Log(ctx, level, "Announcement queued", append(summary,
		"recipients", res.Recipients, "queued", res.Queued, "failed", res.Failed,
		"hasButton", in.Announcement.Button != nil,
		// The admin's request ended first: they may not have seen these
		// counts, and this line is then the only record of them.
		"requestEnded", ctx.Err() != nil)...)

	if res.Recipients > 0 && res.Queued == 0 {
		return res, ErrNoneQueued
	}
	return res, nil
}

// AnnouncementAudienceSize is how many people an announcement sent now would
// reach, for the admin's confirmation (old error: "Failed to count
// recipients").
func (n *Notifier) AnnouncementAudienceSize(ctx context.Context, adminID int64) (int, error) {
	size, err := n.Store.AnnouncementAudienceSize(ctx, adminID)
	if err != nil {
		return 0, fmt.Errorf("counting announcement recipients: %w", err)
	}
	return size, nil
}
