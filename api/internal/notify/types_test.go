package notify

import (
	"reflect"
	"testing"
)

// TestRegistryPinsEachDefault is the tripwire of the old types.test.ts.
//
// A reader's row is written only when they choose, so everyone who never
// chose follows the default below. Changing one therefore moves those
// readers, silently and without them asking.
//
// IF THIS TEST FAILS because you meant to change a default: first write a
// migration that inserts the OLD value as an explicit row for every user who
// has none, so nobody's setting changes under them. Then update this test.
// Adding a new type needs no migration: nobody has an opinion yet.
func TestRegistryPinsEachDefault(t *testing.T) {
	got := map[Type]bool{}
	for _, ty := range OptionalTypes() {
		got[ty] = DefaultFor(ty)
	}
	want := map[Type]bool{
		"admin.announcement":       true,
		"competition.member_added": true,
		"competition.prop_added":   true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("defaults changed: got %v, want %v. Read the comment on this test before editing it.", got, want)
	}
}

// The exact strings are an interface with comms (templates) and with rows
// already stored, and the labels are shown to readers.
func TestRegistryNamesAndOrder(t *testing.T) {
	var names []string
	for _, s := range Registry() {
		names = append(names, string(s.Type))
	}
	want := []string{"competition.member_added", "competition.prop_added", "admin.announcement", "admin.manual_email"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("registry order/names = %v, want %v", names, want)
	}
	labels := map[Type][2]string{
		MemberAdded:  {"Added to a competition", "When someone adds you to a private competition."},
		PropAdded:    {"New props", "When a prop is added to an open competition of yours."},
		Announcement: {"Announcements", "Occasional messages to everyone on Haruspex, like the yearly call for prop ideas."},
	}
	for ty, w := range labels {
		s, _ := Lookup(string(ty))
		if s.Label != w[0] || s.Description != w[1] {
			t.Errorf("%s label/description = %q / %q", ty, s.Label, s.Description)
		}
	}
}

func TestRegistryDoesNotOfferAPreferenceForMailThatIsAlwaysSent(t *testing.T) {
	if IsOptional("admin.manual_email") {
		t.Error("admin.manual_email must not be optional")
	}
	for _, ty := range OptionalTypes() {
		if ty == ManualEmail {
			t.Error("OptionalTypes contains admin.manual_email")
		}
	}
}

func TestRegistryRejectsATypeItDoesNotKnow(t *testing.T) {
	if IsOptional("competition.prop_removed") {
		t.Error("unknown type reported optional")
	}
	if _, ok := Lookup("competition.prop_removed"); ok {
		t.Error("unknown type found")
	}
	if IsOptional("") {
		t.Error("empty type reported optional")
	}
}

func TestRegistryReturnsACopy(t *testing.T) {
	r := Registry()
	r[0].Default = false
	if !DefaultFor(MemberAdded) {
		t.Error("mutating the returned slice changed the registry")
	}
}
