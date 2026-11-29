package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/termio"
)

// Rule 4.4 (Your call S3): every agent box of the space, the ones outside
// the room bound to their exact session.

var outsideDisk = strings.Repeat("d", 32)

// waitingBox is a running box whose proven launch (generation 3, holder)
// reports a permission wait.
func waitingBox(cfg *agentbox.Config, holder string) controllerBoxView {
	b := currentObservation(cfg, "claude-opus-5-5", "max")
	b.State.Conversation.Launch.Holder = holder
	b.State.Session.Holder = holder
	b.State.Conversation.Observed.State = &agentsession.StateView{Kind: chatui.StateWaitingPermission, Source: agentsession.SourceHook, At: time.Now()}
	return b
}

func TestChatOutsideRuntimeListsAgentBoxesOutsideTheRoom(t *testing.T) {
	header := runtimeHeader()
	header.DiskID = outsideDisk
	unproven := waitingBox(&agentbox.Config{Name: "unproven", Agent: "claude"}, "5@t")
	unproven.State.Session.Holder = "6@t" // the running marker is another holder
	view := []controllerBoxView{
		waitingBox(&agentbox.Config{Name: "opus", ID: "box-opus", Agent: "claude"}, "1@t"),   // a member
		waitingBox(&agentbox.Config{Name: "gone", ID: "box-gone", Agent: "claude"}, "2@t"),   // revoked: left the room
		waitingBox(&agentbox.Config{Name: "builder", Agent: "codex"}, "3@t"),                 // never joined: no ID
		waitingBox(&agentbox.Config{Name: "copy", Agent: "codex", Account: "shared"}, "4@t"), // two boxes on one account
		waitingBox(&agentbox.Config{Name: "copy2", Agent: "codex", Account: "shared"}, "7@t"),
		{Config: &agentbox.Config{Name: "shell", Agent: "none"}, State: boxstate.Box{Name: "shell"}}, // agentless
		unproven,
	}
	got := chatOutsideRuntime(header, view)
	names := slices.Sorted(func(yield func(string) bool) {
		for k := range got {
			if !yield(k) {
				return
			}
		}
	})
	if !slices.Equal(names, []string{"builder", "copy", "copy2", "gone", "unproven"}) {
		t.Fatalf("outside boxes: %v", names)
	}
	if l := got["gone"].Launch; l != (chatui.LaunchIdentity{BoxID: "box-gone", Generation: 3, Holder: "2@t", Box: "gone", Disk: outsideDisk}) {
		t.Fatalf("a former member keeps its declaration ID: %+v", l)
	}
	if l := got["builder"].Launch; l != (chatui.LaunchIdentity{Generation: 3, Holder: "3@t", Box: "builder", Disk: outsideDisk}) {
		t.Fatalf("an ID-less box is named by disk, name, generation and holder: %+v", l)
	}
	if got["builder"].State.Kind != chatui.StateWaitingPermission {
		t.Fatalf("the wait is the box's own report: %+v", got["builder"].State)
	}
	if l := got["unproven"].Launch; l != (chatui.LaunchIdentity{}) {
		t.Fatalf("an unproven launch is no session: %+v", l)
	}
}

// The read is pinned to the room's disk: a space of the same name now on
// another disk is a failed read, with no box listed.
func TestChatInventoryIsPinnedToTheRoomsDisk(t *testing.T) {
	s := &chatSession{target: controllerTarget{Space: "work"}, header: chatstream.Header{Bootstrap: managedchat.Bootstrap{DiskID: outsideDisk}}}
	previous := chatInventoryBootstrap
	t.Cleanup(func() { chatInventoryBootstrap = previous })
	chatInventoryBootstrap = func(context.Context, string) (*spaceconfig.Bootstrap, error) {
		return &spaceconfig.Bootstrap{Name: "work", DiskID: strings.Repeat("e", 32)}, nil
	}
	if _, err := s.readInventory(t.Context()); err == nil || !strings.Contains(err.Error(), "another disk") {
		t.Fatalf("another disk was read: %v", err)
	}
}

// An outside box's Full session opens the exact-session form; a member's
// keeps the membership form.
func TestChatAttacherUsesTheExactSessionFormOutsideTheRoom(t *testing.T) {
	r, w, err := termio.TabRequestPair()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	attach := chatAttacher("work", w)
	msg := attach(chatui.AttachTarget{Box: "builder", State: "running", Disk: outsideDisk, Generation: 3, Holder: "3@t"})()
	if res, ok := msg.(chatui.ActionResultMsg); !ok || res.Err != nil {
		t.Fatalf("attach: %+v", msg)
	}
	var got []termio.TabRequest
	go func() { _ = w.Close() }()
	if err := termio.ReadTabRequests(r, func(req termio.TabRequest) { got = append(got, req) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ValidateExactSession() != nil || got[0].ChatRoomID != "" || got[0].ChatDiskID != outsideDisk {
		t.Fatalf("request: %+v", got)
	}
	if args := got[0].ExactSessionArgs(); !slices.Equal(args, []string{"box", "attach", "builder", "--space", "work", "--chat-disk-id", outsideDisk, "--chat-generation", "3", "--chat-holder", "3@t"}) {
		t.Fatalf("argv: %v", args)
	}
}

// The guard flags: a disk or declaration ID given empty or invalid, a
// declaration ID without the disk, or a mix with a membership or start
// consent is refused before anything is read.
func TestChatAttachOutsideFlags(t *testing.T) {
	id := agentbox.NewIdentity()
	for _, c := range []struct {
		flags map[string]string
		ok    bool
	}{
		{map[string]string{"chat-disk-id": outsideDisk}, true},
		{map[string]string{"chat-disk-id": outsideDisk, "chat-declaration-id": id}, true},
		{map[string]string{"chat-disk-id": ""}, false},
		{map[string]string{"chat-disk-id": "nothex"}, false},
		{map[string]string{"chat-declaration-id": id}, false},
		{map[string]string{"chat-disk-id": outsideDisk, "chat-declaration-id": ""}, false},
	} {
		cmd := newAgentboxAttachCmd()
		for k, v := range c.flags {
			if err := cmd.Flags().Set(k, v); err != nil {
				t.Fatal(err)
			}
		}
		if !chatAttachGuardPresent(cmd) {
			t.Fatalf("%v: no guard", c.flags)
		}
		_, _, outside, err := chatAttachOutside(cmd)
		if (err == nil && outside) != c.ok {
			t.Fatalf("%v: outside %v err %v", c.flags, outside, err)
		}
	}
	for _, name := range chatAttachSessionFlags {
		if cmd := newAgentboxAttachCmd(); cmd.Flag(name) == nil || !cmd.Flag(name).Hidden {
			t.Fatal("guard is absent or exposed as everyday CLI", name)
		}
	}
	// Mixed with a membership, or with start consent: refused.
	for _, extra := range []map[string]string{{"chat-room-id": managedchat.NewID(), "chat-member-id": managedchat.NewID(), "chat-box-id": managedchat.NewID()}, {"chat-allow-start": "true"}} {
		cmd := newAgentboxAttachCmd()
		for k, v := range map[string]string{"chat-disk-id": outsideDisk, "chat-generation": "3", "chat-holder": "3@t"} {
			_ = cmd.Flags().Set(k, v)
		}
		for k, v := range extra {
			_ = cmd.Flags().Set(k, v)
		}
		if err := validateChatAttachCommand(cmd, "work", []string{"builder"}); err == nil {
			t.Fatalf("mixed guard accepted: %v", extra)
		}
	}
}

// Under the native lock: another disk, or another declaration ID with the
// same name, generation and holder, is a changed session.
func TestChatAttachOutsideAdmission(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_CHAT_OUTSIDE_NATIVE") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestChatAttachOutsideAdmission$")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_CHAT_OUTSIDE_NATIVE=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture: %v\n%s", err, out)
		}
		return
	}
	disk := t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: outsideDisk, DiskUUID: "fixture", DiskMount: disk, ConfigDir: filepath.Join(disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	id := agentbox.NewIdentity()
	box := boxstate.Box{Name: "builder", Config: &agentbox.Config{Name: "builder", ID: id}}
	for _, c := range []struct {
		disk, declaration string
		ok                bool
	}{
		{outsideDisk, id, true},
		{outsideDisk, "", true},
		{strings.Repeat("e", 32), id, false},
		{outsideDisk, agentbox.NewIdentity(), false},
	} {
		err := validateChatAttachOutside(box, c.disk, c.declaration)
		if (err == nil) != c.ok || err != nil && !errors.Is(err, errChatSessionChanged) {
			t.Fatalf("%+v: %v", c, err)
		}
	}
}

// A screen of a box outside the room joins its exact session with no member
// lookup; a member's resolves its membership again.
func TestChatPeekAttachForABoxOutsideTheRoom(t *testing.T) {
	looked := 0
	resolve := func(context.Context, string) tea.Msg {
		looked++
		return chatui.AttachTargetMsg{Err: errors.New("no member")}
	}
	req := chatui.PeekRequest{Launch: chatui.LaunchIdentity{Generation: 3, Holder: "3@t", Box: "builder", Disk: outsideDisk}}
	box, args, err := chatPeekAttach(t.Context(), "work", resolve, req)
	if err != nil || box != "builder" || looked != 0 ||
		!slices.Equal(args, []string{"box", "attach", "builder", "--space", "work", "--chat-disk-id", outsideDisk, "--chat-generation", "3", "--chat-holder", "3@t"}) {
		t.Fatalf("box %q args %v err %v looked %d", box, args, err, looked)
	}
	if _, _, err := chatPeekAttach(t.Context(), "work", resolve, chatui.PeekRequest{Account: "m", Launch: chatui.LaunchIdentity{BoxID: "b", Generation: 3, Holder: "3@t"}}); err == nil || looked != 1 {
		t.Fatalf("a member's screen resolves its membership: %v (%d)", err, looked)
	}
}
