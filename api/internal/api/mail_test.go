package api_test

import (
	"errors"
	"testing"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

func TestE48AudienceSize(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	h.Notifier.AudienceSize = 7

	out := object(t, h.do(session(admin), "GET", "/announcements/audience-size", ""))
	wantMembers(t, out, "count")
	if out["count"] != 7.0 {
		t.Errorf("count = %v", out["count"])
	}
	wantError(t, h.do(nil, "GET", "/announcements/audience-size", ""), 401, "UNAUTHORIZED", "You must be logged in to send announcements")
	wantError(t, h.do(session(reader), "GET", "/announcements/audience-size", ""), 403, "UNAUTHORIZED", "Only admins can send announcements")
	h.Notifier.AudienceSizeErr = errors.New("down")
	wantError(t, h.do(session(admin), "GET", "/announcements/audience-size", ""), 500, "DATABASE_ERROR", "Failed to count recipients")
}

func TestE49SendAnnouncement(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{})
	const body = `{"subject":"Ideas","body":"Send props.","test":false}`

	t.Run("200 {queued, failed}; the button members may be absent", func(t *testing.T) {
		h.Notifier.AnnounceResult = notify.AnnounceResult{Recipients: 3, Queued: 2, Failed: 1}
		out := object(t, h.do(session(admin), "POST", "/announcements", body))
		wantMembers(t, out, "queued", "failed")
		if out["queued"] != 2.0 || out["failed"] != 1.0 {
			t.Errorf("result = %v", out)
		}
		object(t, h.do(session(admin), "POST", "/announcements", `{"subject":"s","body":"b","button_label":"Go","button_link":"/props/suggest","test":true}`))
		calls := h.Notifier.AnnounceCalls()
		last := calls[len(calls)-1]
		if !last.Test || last.Announcement.Button == nil || last.Announcement.Button.URL != opstest.BaseURL+"/props/suggest" {
			t.Errorf("announce input = %+v", last)
		}
	})
	t.Run("refusals", func(t *testing.T) {
		wantError(t, h.do(nil, "POST", "/announcements", body), 401, "UNAUTHORIZED", "You must be logged in to send announcements")
		wantError(t, h.do(session(reader), "POST", "/announcements", body), 403, "UNAUTHORIZED", "Only admins can send announcements")
		wantError(t, h.do(session(admin), "POST", "/announcements", `{"subject":" ","body":"b","test":false}`), 400, "VALIDATION_ERROR", "Subject and body are both required")
		wantError(t, h.do(session(admin), "POST", "/announcements", `{"subject":"s","body":"b","button_link":"http://x.example","button_label":"Go","test":false}`),
			400, "VALIDATION_ERROR", "Button link must be a path like /props/suggest or an https:// URL")
		// test is required; the strings may not be null.
		wantError(t, h.do(session(admin), "POST", "/announcements", `{"subject":"s","body":"b"}`), 400, "VALIDATION_ERROR", "Invalid request body")
		wantError(t, h.do(session(admin), "POST", "/announcements", `{"subject":"s","body":"b","button_label":null,"test":false}`), 400, "VALIDATION_ERROR", "Invalid request body")
		h.Notifier.AnnounceErr = notify.ErrNoneQueued
		wantError(t, h.do(session(admin), "POST", "/announcements", body), 500, "UNKNOWN_ERROR", "Failed to queue the announcement")
		h.Notifier.AnnounceErr = errors.New("audience query failed")
		wantError(t, h.do(session(admin), "POST", "/announcements", body), 500, "UNKNOWN_ERROR", "Failed to send the announcement")
		h.Notifier.AnnounceErr = nil
	})
	t.Run("bearer: write scope", func(t *testing.T) {
		wantError(t, h.do(opstest.BearerCaller(admin, ops.ScopeRead), "POST", "/announcements", body), 403, "UNAUTHORIZED", "Insufficient scope")
		object(t, h.do(opstest.BearerCaller(admin, ops.ScopeWrite), "POST", "/announcements", body))
	})
}

func TestE50SendManualEmail(t *testing.T) {
	h := newHarness(t)
	admin := h.DB.CreateAdminUser(t, testdb.UserOpts{})
	reader := h.DB.CreateUser(t, testdb.UserOpts{Email: "reader@example.com"})
	path := "/users/" + id(reader.ID) + "/email"
	const body = `{"subject":"Hello","body":"A note."}`

	out := object(t, h.do(session(admin), "POST", path, body))
	wantMembers(t, out, "email")
	if out["email"] != "reader@example.com" {
		t.Errorf("result = %v", out)
	}
	wantError(t, h.do(nil, "POST", path, body), 401, "UNAUTHORIZED", "You must be logged in to send email")
	wantError(t, h.do(session(reader), "POST", path, body), 403, "UNAUTHORIZED", "Only admins can send email")
	wantError(t, h.do(session(admin), "POST", path, `{"subject":"","body":"b"}`), 400, "VALIDATION_ERROR", "Subject and body are both required")
	wantError(t, h.do(session(admin), "POST", path, `{"subject":"s"}`), 400, "VALIDATION_ERROR", "Invalid request body")
	wantError(t, h.do(session(admin), "POST", "/users/2147483000/email", body), 404, "NOT_FOUND", "User not found")
	wantError(t, h.do(session(admin), "POST", "/users/x/email", body), 400, "VALIDATION_ERROR", "Invalid request parameters")
	h.Notifier.ManualEmailErr = errors.New("no topic")
	wantError(t, h.do(session(admin), "POST", path, body), 500, "UNKNOWN_ERROR", "Failed to send email")
}
