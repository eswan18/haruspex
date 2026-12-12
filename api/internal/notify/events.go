package notify

import (
	"strconv"
	"time"
)

// Builder turns typed inputs into the four events. It does no I/O.
//
// Every link is built from BaseURL (APP_BASE_URL) with plain concatenation,
// exactly as the old code did: nothing is trimmed, so a base with a trailing
// slash gives "//". (The old code printed the literal word "undefined" for an
// unset APP_BASE_URL; an empty base here gives root-relative links. That is
// a misconfiguration either way and config validation is the place to catch
// it.)
type Builder struct {
	// BaseURL is APP_BASE_URL, for example "https://haruspex.fyi".
	BaseURL string
	Signer  Signer
	// Now and NewID default to the clock and NewCorrelationID; tests fix
	// them.
	Now   func() time.Time
	NewID func() string
}

// NewBuilder returns a Builder for a base URL and the JWT secret
// (config.AppBaseURL, config.JWTSecret.Reveal()).
func NewBuilder(baseURL, jwtSecret string) *Builder {
	return &Builder{BaseURL: baseURL, Signer: NewSigner(jwtSecret)}
}

func (b *Builder) now() string {
	t := time.Now
	if b.Now != nil {
		t = b.Now
	}
	return ISOTime(t())
}

// NewCorrelation mints a correlation id with the builder's generator.
func (b *Builder) NewCorrelation() string {
	if b.NewID != nil {
		return b.NewID()
	}
	return NewCorrelationID()
}

// ISOTime formats a time like JavaScript's toISOString(): UTC, milliseconds,
// a literal Z.
func ISOTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// ManageLink is the footer's "Manage notifications" target (the account
// page) for mail a reader can turn off, and "" for mail they cannot: a footer
// offering to manage a setting that does not exist would be a lie.
func (b *Builder) ManageLink(t Type) string {
	if !IsOptional(string(t)) {
		return ""
	}
	return b.BaseURL + "/account"
}

// target is the one-element notify entry for an optional type, carrying this
// reader's unsubscribe links. It fails only when no JWT secret is set.
func (b *Builder) target(r Recipient, t Type) (Target, error) {
	links, err := b.Signer.UnsubscribeLinks(b.BaseURL, r.ID, t)
	if err != nil {
		return Target{}, err
	}
	return Target{Email: r.Email, Name: r.Name, UnsubscribeURL: links.Page, UnsubscribePostURL: links.Post}, nil
}

// MemberAddedInput is what competition.member_added needs. The caller has
// already decided it applies (private competition, reader wants it).
type MemberAddedInput struct {
	Recipient       Recipient
	CompetitionID   int64
	CompetitionName string
}

type memberAddedData struct {
	CompetitionName string `json:"competition_name"`
	CompetitionID   int64  `json:"competition_id"`
}

// MemberAdded builds competition.member_added: to the added user only,
// button to the competition, data {competition_name, competition_id}. Q15:
// there is no caller-supplied correlation id and the data carries no role.
func (b *Builder) MemberAdded(in MemberAddedInput) (Event, error) {
	target, err := b.target(in.Recipient, MemberAdded)
	if err != nil {
		return Event{}, err
	}
	correlationID := b.NewCorrelation()
	return Event{
		EventType:     MemberAdded,
		Source:        Source,
		Timestamp:     b.now(),
		CorrelationID: correlationID,
		EventID:       EventID(correlationID, in.Recipient.ID),
		Notify:        []Target{target},
		RecipientID:   in.Recipient.ID,
		NotifyLink:    b.BaseURL + "/competitions/" + itoa(in.CompetitionID),
		ManageLink:    b.ManageLink(MemberAdded),
		Data:          memberAddedData{CompetitionName: in.CompetitionName, CompetitionID: in.CompetitionID},
	}, nil
}

// PropAddedInput describes the prop that was just added.
type PropAddedInput struct {
	CompetitionID    int64
	CompetitionName  string
	PropID           int64
	PropText         string
	ForecastsDueDate *time.Time // nil goes out as JSON null
}

type propAddedData struct {
	CompetitionID    int64   `json:"competition_id"`
	CompetitionName  string  `json:"competition_name"`
	PropID           int64   `json:"prop_id"`
	PropText         string  `json:"prop_text"`
	ForecastsDueDate *string `json:"forecasts_due_date"`
}

// PropAdded builds one competition.prop_added event per recipient, in the
// order given, all sharing correlationID (minted when empty), each with its
// own event id. One event per
// recipient because comms nacks a whole message when any one send fails, so a
// shared event would re-mail everyone before the failure on each redelivery.
func (b *Builder) PropAdded(recipients []Recipient, in PropAddedInput, correlationID string) ([]Event, error) {
	if correlationID == "" {
		correlationID = b.NewCorrelation()
	}
	var due *string
	if in.ForecastsDueDate != nil {
		s := ISOTime(*in.ForecastsDueDate)
		due = &s
	}
	events := make([]Event, 0, len(recipients))
	for _, r := range recipients {
		target, err := b.target(r, PropAdded)
		if err != nil {
			return nil, err
		}
		events = append(events, Event{
			EventType:     PropAdded,
			Source:        Source,
			Timestamp:     b.now(),
			CorrelationID: correlationID,
			EventID:       EventID(correlationID, r.ID),
			Notify:        []Target{target},
			RecipientID:   r.ID,
			NotifyLink:    b.BaseURL + "/competitions/" + itoa(in.CompetitionID) + "/props/" + itoa(in.PropID),
			ManageLink:    b.ManageLink(PropAdded),
			Data: propAddedData{
				CompetitionID:    in.CompetitionID,
				CompetitionName:  in.CompetitionName,
				PropID:           in.PropID,
				PropText:         in.PropText,
				ForecastsDueDate: due,
			},
		})
	}
	return events, nil
}

type announcementData struct {
	Subject     string `json:"subject"`
	Body        string `json:"body"`
	ButtonLabel string `json:"button_label,omitempty"`
}

// AnnouncementEvents builds one admin.announcement event per recipient,
// sharing correlationID (minted when empty; ops mints it itself to log it),
// each with its own event id.
// notify_link is the button's absolute URL and button_label is in data, both
// omitted when the announcement has no button.
func (b *Builder) AnnouncementEvents(recipients []Recipient, a AnnouncementContent, correlationID string) ([]Event, error) {
	if correlationID == "" {
		correlationID = b.NewCorrelation()
	}
	data := announcementData{Subject: a.Subject, Body: a.Body}
	link := ""
	if a.Button != nil {
		data.ButtonLabel = a.Button.Label
		link = a.Button.URL
	}
	events := make([]Event, 0, len(recipients))
	for _, r := range recipients {
		target, err := b.target(r, Announcement)
		if err != nil {
			return nil, err
		}
		events = append(events, Event{
			EventType:     Announcement,
			Source:        Source,
			Timestamp:     b.now(),
			CorrelationID: correlationID,
			EventID:       EventID(correlationID, r.ID),
			Notify:        []Target{target},
			RecipientID:   r.ID,
			NotifyLink:    link,
			ManageLink:    b.ManageLink(Announcement),
			Data:          data,
		})
	}
	return events, nil
}

// ManualEmailInput is the one-to-one email. Subject and Body are what the
// admin typed, already trimmed and validated by the caller.
type ManualEmailInput struct {
	// RecipientID is the user being written to. It names the event (its
	// event id) and its log lines; it is not otherwise sent.
	RecipientID int64
	Email       string
	Name        string
	Subject     string
	Body        string
}

type manualEmailData struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// ManualEmail builds admin.manual_email. It can never be turned off, so it
// has no unsubscribe links, no manage_link and no notify_link. The correlation
// id is minted here and is in the returned event, for the caller's own log
// line.
func (b *Builder) ManualEmail(in ManualEmailInput) Event {
	correlationID := b.NewCorrelation()
	return Event{
		EventType:     ManualEmail,
		Source:        Source,
		Timestamp:     b.now(),
		CorrelationID: correlationID,
		EventID:       EventID(correlationID, in.RecipientID),
		Notify:        []Target{{Email: in.Email, Name: in.Name}},
		RecipientID:   in.RecipientID,
		Data:          manualEmailData{Subject: in.Subject, Body: in.Body},
	}
}

func itoa(n int64) string {
	// strconv without the import noise at every call site.
	return strconv.FormatInt(n, 10)
}
