package legacychat

import (
	"errors"
	"testing"

	"github.com/leogr/yoloctl/internal/managedchat"
)

// The one remedy has one exact text, matches ErrRoom, and is read back from a
// controller status only in that exact form.
func TestRemedyRoundTrip(t *testing.T) {
	const want = "Run yoloctl space upgrade work on the host to move this chat room to the VM service."
	err := Error("work")
	if err.Error() != want || Remedy("work") != want || !errors.Is(err, ErrRoom) {
		t.Fatalf("remedy %q, matches %v", err, errors.Is(err, ErrRoom))
	}
	room := &managedchat.Room{}
	if got := FromStatus(managedchat.Status{Room: room, Pending: []string{want}}); got == nil || got.Error() != want || !errors.Is(got, ErrRoom) {
		t.Fatalf("status remedy %v", got)
	}
	for name, status := range map[string]managedchat.Status{
		"no room":           {Pending: []string{want}},
		"ready":             {Room: room, ServerReady: true, Pending: []string{want}},
		"other pending":     {Room: room, Pending: []string{"runtime observation deadline reached"}},
		"remedy and more":   {Room: room, Pending: []string{want, "another"}},
		"no space":          {Room: room, Pending: []string{Remedy("")}},
		"spaced space":      {Room: room, Pending: []string{Remedy("a b")}},
		"different wording": {Room: room, Pending: []string{"Run yoloctl space upgrade work to move it."}},
	} {
		if got := FromStatus(status); got != nil {
			t.Errorf("%s: %v", name, got)
		}
	}
	if !Is(&managedchat.Room{}) || Is(&managedchat.Room{Backend: managedchat.ServerBackendVM}) || Is(nil) {
		t.Fatal("Is does not follow the backend")
	}
}
