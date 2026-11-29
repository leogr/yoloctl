package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
)

func dismissedIDs(list []chatui.DismissedMessage) []string {
	var out []string
	for _, d := range list {
		out = append(out, d.Channel+"/"+d.ID)
	}
	slices.Sort(out)
	return out
}

// A restart keeps a Dismiss; another person or a recreated room (a new room
// identity) starts with nothing dismissed.
func TestChatDismissedRemembersPerRoomAndAccount(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	room, other := managedchat.NewID(), managedchat.NewID()
	if list, err := loadChatDismissed(room, "mh"); err != nil || len(list) != 0 {
		t.Fatalf("no file yet: %v %v", list, err)
	}
	if _, err := addChatDismissed(room, "mh", "#space", "m1"); err != nil {
		t.Fatal(err)
	}
	list, err := loadChatDismissed(room, "mh")
	if err != nil || !slices.Equal(dismissedIDs(list), []string{"#space/m1"}) {
		t.Fatalf("after a restart: %v %v", list, err)
	}
	for _, c := range []struct{ room, account string }{{room, "mo"}, {other, "mh"}} {
		if list, err := loadChatDismissed(c.room, c.account); err != nil || len(list) != 0 {
			t.Fatalf("%s/%s starts empty: %v %v", c.room, c.account, list, err)
		}
	}
	// The same Dismiss again adds nothing.
	if list, err := addChatDismissed(room, "mh", "#space", "m1"); err != nil || len(list) != 1 {
		t.Fatalf("twice: %v %v", list, err)
	}
	path, _ := layout.ChatDismissedPath(room)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("owner-only file: %v %v", info, err)
	}
}

// Two windows writing in turn keep both, and the second one's answer
// carries the first one's Dismiss.
func TestChatDismissedTwoWindowsKeepBoth(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	room := managedchat.NewID()
	if _, err := addChatDismissed(room, "mh", "#space", "from-window-1"); err != nil {
		t.Fatal(err)
	}
	list, err := addChatDismissed(room, "mh", "#build", "from-window-2")
	if err != nil || !slices.Equal(dismissedIDs(list), []string{"#build/from-window-2", "#space/from-window-1"}) {
		t.Fatalf("second window's answer: %v %v", list, err)
	}
}

// Writes at the same time, each under the lock, lose nothing.
func TestChatDismissedConcurrentWritesKeepAll(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	room := managedchat.NewID()
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := addChatDismissed(room, "mh", "#space", fmt.Sprintf("m%02d", i))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if list, err := loadChatDismissed(room, "mh"); err != nil || len(list) != 16 {
		t.Fatalf("all 16 kept: %d %v", len(list), err)
	}
}

// A link in place of the file is refused, not followed, and its target is
// left as it was; so is a file of another room, or one with unknown fields.
func TestChatDismissedRefusesWhatIsNotThisRoomsList(t *testing.T) {
	home := t.TempDir()
	t.Setenv("YOLOCTL_HOME", home)
	room := managedchat.NewID()
	path, err := layout.ChatDismissedPath(room)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// The link's target is a valid list of this room: following it would
	// be accepted.
	target := filepath.Join(home, "elsewhere.json")
	keep := `{"version":1,"room":"` + room + `","entries":[{"account":"mh","channel":"#space","id":"planted"}]}`
	if err := os.WriteFile(target, []byte(keep), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := loadChatDismissed(room, "mh"); err == nil {
		t.Fatal("a link was followed")
	}
	if _, err := addChatDismissed(room, "mh", "#space", "m1"); err == nil {
		t.Fatal("a link was written through")
	}
	if raw, _ := os.ReadFile(target); string(raw) != keep {
		t.Fatalf("the link's target changed: %q", raw)
	}
	for _, body := range []string{
		`{"version":1,"room":"` + managedchat.NewID() + `","entries":[]}`,
		`{"version":1,"room":"` + room + `","entries":[],"extra":true}`,
		`{"version":2,"room":"` + room + `","entries":[]}`,
	} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadChatDismissed(room, "mh"); err == nil || !strings.Contains(err.Error(), path) {
			t.Fatalf("%s: accepted (%v)", body, err)
		}
	}
}

// A room identity that is not one names no file.
func TestChatDismissedNeedsARoomIdentity(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	for _, room := range []string{"", "../x", "ABC"} {
		if _, err := addChatDismissed(room, "mh", "#space", "m1"); err == nil {
			t.Fatalf("%q accepted", room)
		}
	}
}

// A directory that cannot be written gives the reason; nothing is written.
func TestChatDismissedUnwritableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through directory modes")
	}
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	room := managedchat.NewID()
	path, _ := layout.ChatDismissedPath(room)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if _, err := addChatDismissed(room, "mh", "#space", "m1"); err == nil {
		t.Fatal("written into a read-only directory")
	}
}
