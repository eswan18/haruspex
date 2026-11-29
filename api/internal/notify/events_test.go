package notify

import (
	"os"
	"strings"
	"testing"
	"time"
)

func golden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func assertGolden(t *testing.T, name string, e Event) {
	t.Helper()
	got, err := Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != golden(t, name) {
		t.Errorf("%s message differs\n got: %s\nwant: %s", name, got, golden(t, name))
	}
}

// The message is the event's JSON, byte for byte: no attributes, the
// BaseEvent envelope, correlation_id always present. The goldens are written
// by hand from integrations.md section 3.3 and the old builders.
func TestGoldenMemberAdded(t *testing.T) {
	ev, err := testBuilder().MemberAdded(MemberAddedInput{
		Recipient:       Recipient{ID: 7, Email: "alice@example.com", Name: "Alice"},
		CompetitionID:   3,
		CompetitionName: "Office Pool",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "member_added.json", ev)
}

func TestGoldenPropAdded(t *testing.T) {
	due := time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)
	in := PropAddedInput{CompetitionID: 3, CompetitionName: "Office Pool", PropID: 42,
		PropText: "It snows on the first of December.", ForecastsDueDate: &due}
	evs, err := testBuilder().PropAdded([]Recipient{alice}, in, "")
	if err != nil || len(evs) != 1 {
		t.Fatal(evs, err)
	}
	assertGolden(t, "prop_added.json", evs[0])

	// A null deadline goes through as JSON null, not absent (prop-added.test.ts).
	in.ForecastsDueDate = nil
	evs, _ = testBuilder().PropAdded([]Recipient{alice}, in, "")
	assertGolden(t, "prop_added_no_deadline.json", evs[0])
}

func TestGoldenAnnouncement(t *testing.T) {
	a, err := ValidateAnnouncement(AnnouncementInput{
		Subject: " Ideas for next season ", Body: "Hello <fellow> forecasters & friends,\n\nSend ideas.",
		ButtonLabel: "Suggest a prop", ButtonLink: "/props/suggest",
	}, testBase+"/")
	if err != nil {
		t.Fatal(err)
	}
	r := Recipient{ID: 7, Email: "alice@example.com", Name: "Alice"}
	evs, err := testBuilder().AnnouncementEvents([]Recipient{r}, a, "")
	if err != nil {
		t.Fatal(err)
	}
	assertGolden(t, "announcement.json", evs[0])

	// No button: notify_link and data.button_label are absent.
	a, _ = ValidateAnnouncement(AnnouncementInput{Subject: "Ideas for next season", Body: "Hello <fellow> forecasters & friends,\n\nSend ideas."}, testBase)
	evs, _ = testBuilder().AnnouncementEvents([]Recipient{r}, a, "")
	assertGolden(t, "announcement_no_button.json", evs[0])
}

func TestGoldenManualEmail(t *testing.T) {
	ev := testBuilder().ManualEmail(ManualEmailInput{
		Email: "alice@example.com", Name: "Alice", Subject: "About your account", Body: "Hi Alice,\n\nA note.",
	})
	assertGolden(t, "manual_email.json", ev)
	// It cannot be turned off, so nothing in it offers to.
	for _, bad := range []string{"unsubscribe", "manage_link", "notify_link"} {
		if strings.Contains(golden(t, "manual_email.json"), bad) {
			t.Errorf("manual email carries %s", bad)
		}
	}
}

func TestPropAddedOneEventPerRecipientSharingACorrelationID(t *testing.T) {
	b := testBuilder()
	n := 0
	b.NewID = func() string { n++; return "id-" + string(rune('0'+n)) }
	evs, err := b.PropAdded([]Recipient{alice, bob}, PropAddedInput{CompetitionID: 3, PropID: 42}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || n != 1 {
		t.Fatalf("events = %d, ids minted = %d; want 2 events from one id", len(evs), n)
	}
	if evs[0].CorrelationID != "id-1" || evs[1].CorrelationID != "id-1" {
		t.Errorf("correlation ids = %q, %q", evs[0].CorrelationID, evs[1].CorrelationID)
	}
	for i, r := range []Recipient{alice, bob} {
		if len(evs[i].Notify) != 1 || evs[i].Notify[0].Email != r.Email {
			t.Errorf("event %d notify = %+v", i, evs[i].Notify)
		}
		// The id is stripped from the event but names the token.
		if !strings.Contains(evs[i].Notify[0].UnsubscribeURL, "t="+itoa(r.ID)+"%3Acompetition.prop_added%3A") {
			t.Errorf("event %d unsubscribe url = %q", i, evs[i].Notify[0].UnsubscribeURL)
		}
	}
}

func TestBuildersNeedASecretForOptionalMail(t *testing.T) {
	b := NewBuilder(testBase, "")
	if _, err := b.MemberAdded(MemberAddedInput{Recipient: alice}); err == nil {
		t.Error("MemberAdded without a secret should fail")
	}
	if _, err := b.PropAdded([]Recipient{alice}, PropAddedInput{}, ""); err == nil {
		t.Error("PropAdded without a secret should fail")
	}
	// The one-to-one email carries no link, so it needs no secret.
	_ = b.ManualEmail(ManualEmailInput{Email: "a@b"})
}

func TestISOTimeMatchesToISOString(t *testing.T) {
	if got := ISOTime(time.Date(2026, 1, 2, 3, 4, 5, 6_000_000, time.FixedZone("x", 3600))); got != "2026-01-02T02:04:05.006Z" {
		t.Errorf("ISOTime = %q", got)
	}
}

func TestNewCorrelationIDIsAUUIDv4(t *testing.T) {
	id := NewCorrelationID()
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[14] != '4' || id[18] != '-' || id[23] != '-' {
		t.Errorf("not a v4 uuid: %q", id)
	}
	if id == NewCorrelationID() {
		t.Error("ids repeat")
	}
}
