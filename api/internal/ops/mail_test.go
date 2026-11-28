package ops_test

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eswan18/haruspex/api/internal/notify"
	"github.com/eswan18/haruspex/api/internal/ops"
	"github.com/eswan18/haruspex/api/internal/ops/opstest"
	"github.com/eswan18/haruspex/api/internal/testdb"
)

// Announcements and the one-to-one email (E48 to E50). Ports
// lib/db_actions/admin-announcement.test.ts and admin-email.test.ts under
// their old names (there Pub/Sub and the database were mocked; here the real
// notifier publishes to a notify.Recording over the real database), and
// lib/notifications/announcement.container.test.ts's audience case. The
// refusals and the error mapping are also checked with the fake notifier,
// which can be told to fail in every way.

const (
	mlLoggedIn   = "You must be logged in to send announcements"
	mlAdmins     = "Only admins can send announcements"
	mlNoTest     = "You have no email address on file to send a test to"
	mlEmailLogin = "You must be logged in to send email"
	mlEmailAdmin = "Only admins can send email"
)

var mlValid = ops.AnnouncementSend{Subject: "Ideas for 2027", Body: "Send us your props."}

// mlReal is a service with the production notifier and a recording
// publisher, on its own database.
func mlReal(t *testing.T) (*opstest.Env, *notify.Recording) {
	t.Helper()
	d := testdb.New(t)
	n, rec := opstest.RealNotifier(d)
	return opstest.NewWithNotifier(t, d, n), rec
}

// mlJSON is an event as it goes on the wire, decoded generically.
func mlJSON(t *testing.T, e notify.Event) map[string]any {
	t.Helper()
	raw, err := notify.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func mlEmails(events []notify.Event) []string {
	var out []string
	for _, e := range events {
		for _, n := range e.Notify {
			out = append(out, n.Email)
		}
	}
	return out
}

func TestSendAnnouncement(t *testing.T) {
	t.Run("publishes one event per recipient, sharing a correlation id", func(t *testing.T) {
		env, rec := mlReal(t)
		d := env.DB
		// Only these three are in the audience: the seeded System Admin opts
		// out.
		d.SetNotificationPreference(t, 1, "admin.announcement", false)
		admin := d.CreateAdminUser(t, testdb.UserOpts{Name: "Admin", Email: "admin@example.com"})
		alice := d.CreateUser(t, testdb.UserOpts{Name: "Alice", Email: "alice@example.com"})
		bob := d.CreateUser(t, testdb.UserOpts{Name: "Bob", Email: "bob@example.com"})

		got, err := env.Svc.SendAnnouncement(ctx, caller(admin), mlValid)
		wantOK(t, err)
		if *got != (ops.AnnouncementResult{Queued: 3, Failed: 0}) {
			t.Errorf("result = %+v", *got)
		}
		events := rec.Events()
		if emails := mlEmails(events); !slices.Equal(emails, []string{"admin@example.com", "alice@example.com", "bob@example.com"}) {
			t.Fatalf("recipients = %v (one event each, by user id)", emails)
		}
		for i, e := range events {
			if len(e.Notify) != 1 || e.CorrelationID == "" || e.CorrelationID != events[0].CorrelationID {
				t.Errorf("event %d = %+v", i, e)
			}
		}
		first := mlJSON(t, events[1])
		if first["event_type"] != "admin.announcement" || first["source"] != "haruspex" || first["manage_link"] != "https://haruspex.test/account" {
			t.Errorf("event = %v", first)
		}
		if _, has := first["notify_link"]; has {
			t.Errorf("notify_link present without a button: %v", first["notify_link"])
		}
		data := first["data"].(map[string]any)
		if data["subject"] != "Ideas for 2027" || data["body"] != "Send us your props." {
			t.Errorf("data = %v", data)
		}
		if _, has := data["button_label"]; has {
			t.Errorf("button_label present without a button")
		}
		target := first["notify"].([]any)[0].(map[string]any)
		prefix := "https://haruspex.test/unsubscribe?t=" + mlID(alice.ID) + "%3Aadmin.announcement%3A"
		if target["email"] != "alice@example.com" || target["name"] != "Alice" ||
			!strings.HasPrefix(target["unsubscribe_url"].(string), prefix) ||
			!strings.HasPrefix(target["unsubscribe_post_url"].(string), "https://haruspex.test/api/unsubscribe?t="+mlID(alice.ID)+"%3Aadmin.announcement%3A") {
			t.Errorf("target = %v", target)
		}
		_ = bob
	})

	t.Run("carries the button as notify_link and button_label", func(t *testing.T) {
		env, rec := mlReal(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		in := mlValid
		in.ButtonLabel, in.ButtonLink = "Suggest a prop", "/props/suggest"
		_, err := env.Svc.SendAnnouncement(ctx, caller(admin), in)
		wantOK(t, err)
		e := mlJSON(t, rec.Events()[0])
		if e["notify_link"] != "https://haruspex.test/props/suggest" || e["data"].(map[string]any)["button_label"] != "Suggest a prop" {
			t.Errorf("event = %v", e)
		}
	})

	t.Run("sends a test copy to the admin alone, without reading the audience", func(t *testing.T) {
		env, rec := mlReal(t)
		d := env.DB
		admin := d.CreateAdminUser(t, testdb.UserOpts{Name: "Admin", Email: "admin@example.com"})
		d.CreateUser(t, testdb.UserOpts{})
		// Whatever their own setting says: they asked to see it.
		d.SetNotificationPreference(t, admin.ID, "admin.announcement", false)
		in := mlValid
		in.Test = true
		got, err := env.Svc.SendAnnouncement(ctx, caller(admin), in)
		wantOK(t, err)
		if *got != (ops.AnnouncementResult{Queued: 1, Failed: 0}) {
			t.Errorf("result = %+v", *got)
		}
		events := rec.Events()
		if len(events) != 1 || len(events[0].Notify) != 1 || events[0].Notify[0].Email != "admin@example.com" || events[0].Notify[0].Name != "Admin" {
			t.Errorf("events = %+v", events)
		}
		// Unsubscribe link and all: what they see is what everyone will get.
		if events[0].Notify[0].UnsubscribeURL == "" {
			t.Error("the test copy has no unsubscribe link")
		}
	})

	t.Run("counts a failed publish without stopping the rest", func(t *testing.T) {
		env, rec := mlReal(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		var calls atomic.Int32
		rec.FailFor = func(notify.Event) error {
			if calls.Add(1) == 1 {
				return errors.New("pubsub down")
			}
			return nil
		}
		// The audience: the System Admin and this admin.
		got, err := env.Svc.SendAnnouncement(ctx, caller(admin), mlValid)
		wantOK(t, err)
		if *got != (ops.AnnouncementResult{Queued: 1, Failed: 1}) {
			t.Errorf("result = %+v", *got)
		}
	})

	t.Run("fails when nothing could be queued", func(t *testing.T) {
		env, rec := mlReal(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		rec.Err = errors.New("pubsub down")
		_, err := env.Svc.SendAnnouncement(ctx, caller(admin), mlValid)
		opstest.WantError(t, err, ops.CodeUnknown, "Failed to queue the announcement")
	})

	t.Run("refuses an invalid announcement before publishing anything", func(t *testing.T) {
		env, rec := mlReal(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		in := mlValid
		in.ButtonLabel = "Go"
		_, err := env.Svc.SendAnnouncement(ctx, caller(admin), in)
		opstest.WantError(t, err, ops.CodeValidation, "A button needs both a label and a link, or neither")
		if len(rec.Events()) != 0 {
			t.Error("published anyway")
		}
	})

	t.Run("refuses when signed out", func(t *testing.T) {
		env := opstest.New(t)
		_, err := env.Svc.SendAnnouncement(ctx, opstest.Anonymous, mlValid)
		opstest.WantError(t, err, ops.CodeUnauthorized, mlLoggedIn)
		if len(env.Notifier.AnnounceCalls()) != 0 {
			t.Error("published anyway")
		}
	})

	t.Run("refuses a non-admin, since the layout gate does not cover server actions", func(t *testing.T) {
		env := opstest.New(t)
		reader := env.DB.CreateUser(t, testdb.UserOpts{})
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		for _, c := range []*ops.Caller{caller(reader), {User: caller(reader).User, Impersonator: &caller(admin).User}} {
			_, err := env.Svc.SendAnnouncement(ctx, c, mlValid)
			opstest.WantError(t, err, ops.CodeUnauthorized, mlAdmins)
		}
		if len(env.Notifier.AnnounceCalls()) != 0 {
			t.Error("published anyway")
		}
	})

	t.Run("an empty audience is a success with nothing queued", func(t *testing.T) {
		env, rec := mlReal(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		env.DB.SetNotificationPreference(t, 1, "admin.announcement", false)
		env.DB.SetNotificationPreference(t, admin.ID, "admin.announcement", false)
		got, err := env.Svc.SendAnnouncement(ctx, caller(admin), mlValid)
		wantOK(t, err)
		if *got != (ops.AnnouncementResult{}) || len(rec.Events()) != 0 {
			t.Errorf("result = %+v, events = %d", *got, len(rec.Events()))
		}
	})

	t.Run("a test with no address of one's own is refused", func(t *testing.T) {
		env := opstest.New(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		c := caller(admin)
		for _, blank := range []string{"", "  \t", "\u00a0\ufeff"} {
			c.User.Email = blank
			in := mlValid
			in.Test = true
			_, err := env.Svc.SendAnnouncement(ctx, c, in)
			opstest.WantError(t, err, ops.CodeValidation, mlNoTest)
		}
		if len(env.Notifier.AnnounceCalls()) != 0 {
			t.Error("published anyway")
		}
	})

	t.Run("hands notify the trimmed announcement, the admin and the test switch", func(t *testing.T) {
		env := opstest.New(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{Name: "The Admin"})
		_, err := env.Svc.SendAnnouncement(ctx, caller(admin), ops.AnnouncementSend{
			Subject: "  Subject  ", Body: "\nBody\n", ButtonLabel: " Go ", ButtonLink: " https://Example.com ", Test: true,
		})
		wantOK(t, err)
		calls := env.Notifier.AnnounceCalls()
		if len(calls) != 1 {
			t.Fatalf("calls = %+v", calls)
		}
		got := calls[0]
		if got.Admin != (notify.Recipient{ID: admin.ID, Email: admin.Email, Name: "The Admin"}) || !got.Test ||
			got.Announcement.Subject != "Subject" || got.Announcement.Body != "Body" || got.Announcement.Button == nil ||
			*got.Announcement.Button != (notify.Button{Label: "Go", URL: "https://example.com/"}) {
			t.Errorf("announce input = %+v (button %+v)", got, got.Announcement.Button)
		}
	})

	t.Run("notify's failures map to the old answers", func(t *testing.T) {
		for _, tc := range []struct {
			err  error
			want string
		}{
			{notify.ErrNoneQueued, "UNKNOWN_ERROR: Failed to queue the announcement"},
			{notify.ErrNoTestAddress, "VALIDATION_ERROR: " + mlNoTest},
			{errors.New("resolving the announcement audience: connection refused"), "UNKNOWN_ERROR: Failed to send the announcement"},
		} {
			env := opstest.New(t)
			admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
			env.Notifier.AnnounceErr = tc.err
			_, err := env.Svc.SendAnnouncement(ctx, caller(admin), mlValid)
			if got := outcome("", err); got != tc.want {
				t.Errorf("%v: got %s, want %s", tc.err, got, tc.want)
			}
		}
	})

	// lib/announcement.ts's rules, through the operation: all four strings
	// trimmed, first failure wins, in this order.
	long := func(n int) string { return strings.Repeat("x", n) }
	for _, tc := range []struct {
		name string
		in   ops.AnnouncementSend
		want string // "" = accepted
	}{
		{"subject blank", ops.AnnouncementSend{Subject: "  ", Body: "b"}, "Subject and body are both required"},
		{"body blank", ops.AnnouncementSend{Subject: "s", Body: "\n\t"}, "Subject and body are both required"},
		{"subject 200", ops.AnnouncementSend{Subject: long(200), Body: "b"}, ""},
		{"subject 201", ops.AnnouncementSend{Subject: long(201), Body: "b"}, "Subject must be 200 characters or fewer"},
		{"subject 201 once trimmed is 200", ops.AnnouncementSend{Subject: " " + long(200) + " ", Body: "b"}, ""},
		{"body 10000", ops.AnnouncementSend{Subject: "s", Body: long(10000)}, ""},
		{"body 10001", ops.AnnouncementSend{Subject: "s", Body: long(10001)}, "Body must be 10000 characters or fewer"},
		{"a long subject is reported before a long body", ops.AnnouncementSend{Subject: long(201), Body: long(10001)}, "Subject must be 200 characters or fewer"},
		{"label without link", ops.AnnouncementSend{Subject: "s", Body: "b", ButtonLabel: "Go"}, "A button needs both a label and a link, or neither"},
		{"link without label", ops.AnnouncementSend{Subject: "s", Body: "b", ButtonLink: "/x"}, "A button needs both a label and a link, or neither"},
		{"blank label and link: no button", ops.AnnouncementSend{Subject: "s", Body: "b", ButtonLabel: " ", ButtonLink: " "}, ""},
		{"label 61", ops.AnnouncementSend{Subject: "s", Body: "b", ButtonLabel: long(61), ButtonLink: "/x"}, "Button label must be 60 characters or fewer"},
		{"link 2001", ops.AnnouncementSend{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonLink: "/" + long(2000)}, "Button link must be 2000 characters or fewer"},
		{"a path", ops.AnnouncementSend{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonLink: "/props/suggest"}, ""},
		{"another site through //", ops.AnnouncementSend{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonLink: "//evil.example"}, "Button link must be a path like /props/suggest or an https:// URL"},
		{"http", ops.AnnouncementSend{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonLink: "http://example.com"}, "Button link must be a path like /props/suggest or an https:// URL"},
		{"not a URL", ops.AnnouncementSend{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonLink: "props/suggest"}, "Button link must be a path like /props/suggest or an https:// URL"},
		{"https", ops.AnnouncementSend{Subject: "s", Body: "b", ButtonLabel: "Go", ButtonLink: "https://example.com/x"}, ""},
	} {
		t.Run("validation: "+tc.name, func(t *testing.T) {
			env := opstest.New(t)
			admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
			_, err := env.Svc.SendAnnouncement(ctx, caller(admin), tc.in)
			if tc.want == "" {
				wantOK(t, err)
				return
			}
			opstest.WantError(t, err, ops.CodeValidation, tc.want)
			if err.(*ops.Error).Fields != nil {
				t.Error("announcement validation carries field errors")
			}
			if len(env.Notifier.AnnounceCalls()) != 0 {
				t.Error("published anyway")
			}
		})
	}
}

func TestGetAnnouncementAudienceSize(t *testing.T) {
	t.Run("counts the audience for an admin", func(t *testing.T) {
		env, _ := mlReal(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		env.DB.CreateUser(t, testdb.UserOpts{})
		n, err := env.Svc.AnnouncementAudienceSize(ctx, caller(admin))
		wantOK(t, err)
		// The System Admin, the admin (the sender is counted) and the user.
		if n != 3 {
			t.Errorf("count = %d", n)
		}
	})

	t.Run("refuses a non-admin", func(t *testing.T) {
		env := opstest.New(t)
		reader := env.DB.CreateUser(t, testdb.UserOpts{})
		_, err := env.Svc.AnnouncementAudienceSize(ctx, caller(reader))
		opstest.WantError(t, err, ops.CodeUnauthorized, mlAdmins)
		_, err = env.Svc.AnnouncementAudienceSize(ctx, opstest.Anonymous)
		opstest.WantError(t, err, ops.CodeUnauthorized, mlLoggedIn)
	})

	t.Run("a failed count is the generic database error", func(t *testing.T) {
		env := opstest.New(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		env.Notifier.AudienceSizeErr = errors.New("connection refused")
		_, err := env.Svc.AnnouncementAudienceSize(ctx, caller(admin))
		opstest.WantError(t, err, ops.CodeDatabase, "Failed to count recipients")
	})

	t.Run("is every active user who has not opted out, the sender included", func(t *testing.T) {
		env, rec := mlReal(t)
		d := env.DB
		admin := d.CreateAdminUser(t, testdb.UserOpts{})
		active := d.CreateUser(t, testdb.UserOpts{})
		optedIn := d.CreateUser(t, testdb.UserOpts{})
		optedOut := d.CreateUser(t, testdb.UserOpts{})
		deactivated := d.CreateDeactivatedUser(t, testdb.UserOpts{})
		noAddress := d.CreateUser(t, testdb.UserOpts{})
		if _, err := d.Owner.Exec(ctx, `UPDATE users SET email = '' WHERE id = $1`, noAddress.ID); err != nil {
			t.Fatal(err)
		}
		d.SetNotificationPreference(t, optedOut.ID, "admin.announcement", false)
		d.SetNotificationPreference(t, optedIn.ID, "admin.announcement", true)
		// Turning a different notification off must not count here.
		d.SetNotificationPreference(t, active.ID, "competition.prop_added", false)

		n, err := env.Svc.AnnouncementAudienceSize(ctx, caller(admin))
		wantOK(t, err)
		_, err = env.Svc.SendAnnouncement(ctx, caller(admin), mlValid)
		wantOK(t, err)
		emails := mlEmails(rec.Events())
		for _, u := range []testdb.User{admin, active, optedIn} {
			if !slices.Contains(emails, u.Email) {
				t.Errorf("%s is missing", u.Email)
			}
		}
		for _, u := range []testdb.User{optedOut, deactivated} {
			if slices.Contains(emails, u.Email) {
				t.Errorf("%s was mailed", u.Email)
			}
		}
		if slices.Contains(emails, "") {
			t.Error("an empty address was mailed")
		}
		// The System Admin is the fourth.
		if n != 4 || len(emails) != 4 {
			t.Errorf("count = %d, mailed = %v", n, emails)
		}
	})
}

func TestSendManualEmail(t *testing.T) {
	valid := ops.ManualEmailSend{Subject: "About your account", Body: "Please read."}

	t.Run("publishes an admin.manual_email event for the recipient", func(t *testing.T) {
		env, rec := mlReal(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		alice := env.DB.CreateUser(t, testdb.UserOpts{Name: "Alice", Email: "alice@example.com"})
		got, err := env.Svc.SendManualEmail(ctx, caller(admin), alice.ID, valid)
		wantOK(t, err)
		if got.Email != "alice@example.com" {
			t.Errorf("result = %+v", got)
		}
		events := rec.Events()
		if len(events) != 1 {
			t.Fatalf("events = %+v", events)
		}
		e := mlJSON(t, events[0])
		want := map[string]any{"email": "alice@example.com", "name": "Alice"}
		notifyList := e["notify"].([]any)
		if e["event_type"] != "admin.manual_email" || e["source"] != "haruspex" || len(notifyList) != 1 ||
			!mapsEqual(notifyList[0].(map[string]any), want) {
			t.Errorf("event = %v", e)
		}
		if data := e["data"].(map[string]any); data["subject"] != "About your account" || data["body"] != "Please read." || len(data) != 2 {
			t.Errorf("data = %v", data)
		}
		// Cannot be turned off: no manage link, no button.
		if _, has := e["manage_link"]; has {
			t.Error("a manual email has a manage link")
		}
		if _, has := e["notify_link"]; has {
			t.Error("a manual email has a button")
		}
	})

	t.Run("refuses when signed out", func(t *testing.T) {
		env := opstest.New(t)
		target := env.DB.CreateUser(t, testdb.UserOpts{})
		_, err := env.Svc.SendManualEmail(ctx, opstest.Anonymous, target.ID, valid)
		opstest.WantError(t, err, ops.CodeUnauthorized, mlEmailLogin)
		if len(env.Notifier.ManualEmailCalls()) != 0 {
			t.Error("published anyway")
		}
	})

	t.Run("refuses a non-admin, since the layout gate does not cover server actions", func(t *testing.T) {
		env := opstest.New(t)
		reader := env.DB.CreateUser(t, testdb.UserOpts{})
		_, err := env.Svc.SendManualEmail(ctx, caller(reader), reader.ID, valid)
		opstest.WantError(t, err, ops.CodeUnauthorized, mlEmailAdmin)
		if len(env.Notifier.ManualEmailCalls()) != 0 {
			t.Error("published anyway")
		}
	})

	t.Run("refuses an empty or whitespace-only subject or body", func(t *testing.T) {
		env := opstest.New(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		target := env.DB.CreateUser(t, testdb.UserOpts{})
		for _, bad := range []ops.ManualEmailSend{{Subject: "   ", Body: "b"}, {Subject: "s", Body: "\n\n"}} {
			_, err := env.Svc.SendManualEmail(ctx, caller(admin), target.ID, bad)
			opstest.WantError(t, err, ops.CodeValidation, "Subject and body are both required")
		}
		if len(env.Notifier.ManualEmailCalls()) != 0 {
			t.Error("published anyway")
		}
	})

	t.Run("trims before publishing, so comms never sees padded content", func(t *testing.T) {
		env := opstest.New(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		target := env.DB.CreateUser(t, testdb.UserOpts{Name: "Tara"})
		_, err := env.Svc.SendManualEmail(ctx, caller(admin), target.ID, ops.ManualEmailSend{Subject: "  Hi  ", Body: "  There  "})
		wantOK(t, err)
		calls := env.Notifier.ManualEmailCalls()
		want := notify.ManualEmailNotice{Email: target.Email, Name: "Tara", Subject: "Hi", Body: "There", SenderID: admin.ID, TargetUserID: target.ID}
		if len(calls) != 1 || calls[0] != want {
			t.Errorf("calls = %+v, want %+v", calls, want)
		}
	})

	t.Run("refuses an over-long subject or body", func(t *testing.T) {
		env := opstest.New(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		target := env.DB.CreateUser(t, testdb.UserOpts{})
		_, err := env.Svc.SendManualEmail(ctx, caller(admin), target.ID, ops.ManualEmailSend{Subject: strings.Repeat("x", 201), Body: "b"})
		opstest.WantError(t, err, ops.CodeValidation, "Subject must be 200 characters or fewer")
		_, err = env.Svc.SendManualEmail(ctx, caller(admin), target.ID, ops.ManualEmailSend{Subject: "s", Body: strings.Repeat("x", 10_001)})
		opstest.WantError(t, err, ops.CodeValidation, "Body must be 10000 characters or fewer")
		_, err = env.Svc.SendManualEmail(ctx, caller(admin), target.ID, ops.ManualEmailSend{Subject: strings.Repeat("x", 200), Body: strings.Repeat("x", 10_000)})
		wantOK(t, err)
		if len(env.Notifier.ManualEmailCalls()) != 1 {
			t.Error("an over-long email was published")
		}
	})

	t.Run("refuses when the user does not exist", func(t *testing.T) {
		env := opstest.New(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		_, err := env.Svc.SendManualEmail(ctx, caller(admin), missingID, valid)
		opstest.WantError(t, err, ops.CodeNotFound, "User not found")
		if len(env.Notifier.ManualEmailCalls()) != 0 {
			t.Error("published anyway")
		}
	})

	t.Run("refuses when the user has a blank email rather than addressing nobody", func(t *testing.T) {
		env := opstest.New(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		target := env.DB.CreateUser(t, testdb.UserOpts{})
		if _, err := env.DB.Owner.Exec(ctx, `UPDATE users SET email = '  ' WHERE id = $1`, target.ID); err != nil {
			t.Fatal(err)
		}
		_, err := env.Svc.SendManualEmail(ctx, caller(admin), target.ID, valid)
		opstest.WantError(t, err, ops.CodeValidation, "That user has no email address on file")
		if len(env.Notifier.ManualEmailCalls()) != 0 {
			t.Error("published anyway")
		}
	})

	t.Run("reports failure when publishing throws, rather than claiming success", func(t *testing.T) {
		env, rec := mlReal(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		target := env.DB.CreateUser(t, testdb.UserOpts{})
		rec.Err = errors.New("no topic")
		_, err := env.Svc.SendManualEmail(ctx, caller(admin), target.ID, valid)
		opstest.WantError(t, err, ops.CodeUnknown, "Failed to send email")
	})

	t.Run("sets a correlation id, which is what joins this log to comms' log", func(t *testing.T) {
		env, rec := mlReal(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		target := env.DB.CreateUser(t, testdb.UserOpts{})
		_, err := env.Svc.SendManualEmail(ctx, caller(admin), target.ID, valid)
		wantOK(t, err)
		if id := rec.Events()[0].CorrelationID; !regexp.MustCompile(`^[0-9a-f-]{36}$`).MatchString(id) {
			t.Errorf("correlation id = %q", id)
		}
	})

	t.Run("a deactivated user is mailed like anyone else", func(t *testing.T) {
		env, rec := mlReal(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		gone := env.DB.CreateDeactivatedUser(t, testdb.UserOpts{})
		got, err := env.Svc.SendManualEmail(ctx, caller(admin), gone.ID, valid)
		wantOK(t, err)
		if got.Email != gone.Email || len(rec.Events()) != 1 {
			t.Errorf("result = %+v, events = %d", got, len(rec.Events()))
		}
	})

	t.Run("a failed read of the user is the old catch-all, UNKNOWN_ERROR", func(t *testing.T) {
		env := opstest.New(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		_, err := env.Svc.SendManualEmail(cancelled(), caller(admin), admin.ID, valid)
		opstest.WantError(t, err, ops.CodeUnknown, "Failed to send email")
	})

	t.Run("the fake notifier's failure is reported too", func(t *testing.T) {
		env := opstest.New(t)
		admin := env.DB.CreateAdminUser(t, testdb.UserOpts{})
		env.Notifier.ManualEmailErr = errors.New("queueing manual email: no topic")
		_, err := env.Svc.SendManualEmail(ctx, caller(admin), admin.ID, valid)
		opstest.WantError(t, err, ops.CodeUnknown, "Failed to send email")
	})
}

func mapsEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func mlID(n int64) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}
