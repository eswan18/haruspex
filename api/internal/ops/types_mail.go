package ops

func init() {
	registerTypes("3.13 Announcements and email", AnnouncementSend{}, AnnouncementResult{}, ManualEmailSend{}, ManualEmailResult{})
}

// AnnouncementSend is E49's body. All four strings are trimmed before they
// are checked; an absent button label or link is "". Test sends the
// announcement to the caller alone.
type AnnouncementSend struct {
	Subject     string `json:"subject"`
	Body        string `json:"body"`
	ButtonLabel string `json:"button_label,omitempty"`
	ButtonLink  string `json:"button_link,omitempty"`
	Test        bool   `json:"test"`
}

// AnnouncementResult is how an announcement went: events handed to Pub/Sub
// (not delivered) and publishes that failed.
type AnnouncementResult struct {
	Queued int64 `json:"queued"`
	Failed int64 `json:"failed"`
}

// ManualEmailSend is E50's body; the recipient is the path's user.
type ManualEmailSend struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// ManualEmailResult is the address the one-to-one email was queued for.
type ManualEmailResult struct {
	Email string `json:"email"`
}
