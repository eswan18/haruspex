package ops

import (
	"context"
	"errors"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/rules"
	"github.com/eswan18/haruspex/api/internal/store"
)

// Announcements and the one-to-one email (E48 to E50,
// A/admin-announcement.ts and A/admin-email.ts). Neither writes to the
// database: both publish events for the comms service through the
// notifier, and "queued" means handed to Pub/Sub, not delivered. Subjects
// and bodies are never logged.

// announcementGate is the old requireAdmin: signed in, then site admin.
func announcementGate(caller *Caller) error {
	if caller.Anonymous() {
		return Unauthorized("You must be logged in to send announcements")
	}
	if !caller.IsAdmin() {
		return Unauthorized("Only admins can send announcements")
	}
	return nil
}

// unknownFailure is the end of the error path of the two operations whose
// old catch block answered UNKNOWN_ERROR (a publish, not a query, is what
// usually fails there): an *Error passes through, anything else is logged and
// becomes Unknown(message) with the cause kept for logs.
func (s *Service) unknownFailure(ctx context.Context, operation, message string, err error) error {
	var opErr *Error
	if errors.As(err, &opErr) {
		return opErr
	}
	s.logFailure(ctx, operation, message, err)
	return Unknown(message).WithCause(err)
}

var errNoNotifier = errors.New("ops: no notifier configured")

// AnnouncementAudienceSize counts who an announcement sent now would reach
// (E48, A/getAnnouncementAudienceSize): active users with a non-empty email
// who are not test accounts and have not turned admin.announcement off
// (default on), the sender included. Read as the caller under row-level
// security, as before.
func (s *Service) AnnouncementAudienceSize(ctx context.Context, caller *Caller) (int64, error) {
	const operation = "getAnnouncementAudienceSize"
	if err := announcementGate(caller); err != nil {
		return 0, err
	}
	if s.notifier == nil {
		return 0, s.failure(ctx, operation, "Failed to count recipients", errNoNotifier)
	}
	n, err := s.notifier.AnnouncementAudienceSize(ctx, caller.User.ID)
	if err != nil {
		return 0, s.failure(ctx, operation, "Failed to count recipients", err)
	}
	return int64(n), nil
}

// SendAnnouncement sends an announcement to its audience (E48's), or with
// in.Test to the caller alone whatever their own preference says (E49,
// A/sendAnnouncement). One admin.announcement event per recipient, all
// sharing one correlation id.
//
// In the old order: the gate; validation (rules.ValidateAnnouncement against
// APP_BASE_URL, the seven messages, first failure only, no field errors); for
// a test, a blank caller address is "You have no email address on file to
// send a test to"; then the publish. A failed publish is counted, not fatal:
// the result says how many were queued and how many failed. With recipients
// and nothing queued it is UNKNOWN_ERROR "Failed to queue the announcement";
// any other failure (the audience query included) is UNKNOWN_ERROR "Failed to
// send the announcement". An empty audience is a success with 0 and 0.
func (s *Service) SendAnnouncement(ctx context.Context, caller *Caller, in AnnouncementSend) (*AnnouncementResult, error) {
	const operation = "sendAnnouncement"
	if err := announcementGate(caller); err != nil {
		return nil, err
	}
	checked, err := rules.ValidateAnnouncement(rules.AnnouncementInput{
		Subject: in.Subject, Body: in.Body, ButtonLabel: in.ButtonLabel, ButtonLink: in.ButtonLink,
	}, s.cfg.AppBaseURL)
	if err != nil {
		var ve *rules.ValidationError
		if errors.As(err, &ve) {
			return nil, Validation(ve.Message)
		}
		return nil, s.unknownFailure(ctx, operation, "Failed to send the announcement", err)
	}
	const noTestAddress = "You have no email address on file to send a test to"
	// JavaScript's trim, checked here: notify's own check trims slightly
	// differently (it also strips U+0085).
	if in.Test && rules.TrimText(caller.User.Email) == "" {
		return nil, Validation(noTestAddress)
	}
	if s.notifier == nil {
		return nil, s.unknownFailure(ctx, operation, "Failed to send the announcement", errNoNotifier)
	}
	content := notify.AnnouncementContent{Subject: checked.Subject, Body: checked.Body}
	if checked.Button != nil {
		content.Button = &notify.Button{Label: checked.Button.Label, URL: checked.Button.URL}
	}
	res, err := s.notifier.Announce(ctx, notify.AnnounceInput{
		Admin:        notify.Recipient{ID: caller.User.ID, Email: caller.User.Email, Name: caller.User.Name},
		Announcement: content,
		Test:         in.Test,
	})
	switch {
	case errors.Is(err, notify.ErrNoTestAddress):
		return nil, Validation(noTestAddress)
	case errors.Is(err, notify.ErrNoneQueued):
		return nil, s.unknownFailure(ctx, operation, "Failed to queue the announcement", err)
	case err != nil:
		return nil, s.unknownFailure(ctx, operation, "Failed to send the announcement", err)
	}
	return &AnnouncementResult{Queued: int64(res.Queued), Failed: int64(res.Failed)}, nil
}

// SendManualEmail queues one hand-written email to one user (E50,
// A/sendManualEmail) and returns the address it was queued for. The publish
// is waited for: the admin chose to send it and must hear if it did not go.
//
// In the old order: signed in, then site admin; subject and body trimmed and
// checked (rules.ValidateManualEmail); the user read from v_users on the bare
// pool; "User not found"; a blank address is "That user has no email address
// on file"; the publish. Every failure after validation that is not one of
// those refusals, the read included, is UNKNOWN_ERROR "Failed to send email"
// (the old catch block).
//
// TRAP, reproduced: deactivated users are NOT excluded; they are mailed like
// anyone else (announcements and automatic mail skip them).
func (s *Service) SendManualEmail(ctx context.Context, caller *Caller, userID int64, in ManualEmailSend) (*ManualEmailResult, error) {
	const operation = "sendManualEmail"
	if caller.Anonymous() {
		return nil, Unauthorized("You must be logged in to send email")
	}
	if !caller.IsAdmin() {
		return nil, Unauthorized("Only admins can send email")
	}
	subject, body, err := rules.ValidateManualEmail(in.Subject, in.Body)
	if err != nil {
		var ve *rules.ValidationError
		if errors.As(err, &ve) {
			return nil, Validation(ve.Message)
		}
		return nil, s.unknownFailure(ctx, operation, "Failed to send email", err)
	}
	recipient, err := store.GetUser(ctx, s.pool, userID)
	if err != nil {
		return nil, s.unknownFailure(ctx, operation, "Failed to send email", err)
	}
	if recipient == nil {
		return nil, NotFound("User not found")
	}
	if rules.TrimText(recipient.Email) == "" {
		return nil, Validation("That user has no email address on file")
	}
	if s.notifier == nil {
		return nil, s.unknownFailure(ctx, operation, "Failed to send email", errNoNotifier)
	}
	if _, err := s.notifier.ManualEmail(ctx, notify.ManualEmailNotice{
		Email: recipient.Email, Name: recipient.Name, Subject: subject, Body: body,
		SenderID: caller.User.ID, TargetUserID: userID,
	}); err != nil {
		return nil, s.unknownFailure(ctx, operation, "Failed to send email", err)
	}
	return &ManualEmailResult{Email: recipient.Email}, nil
}
