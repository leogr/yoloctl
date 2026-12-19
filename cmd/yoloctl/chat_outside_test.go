package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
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
	b.Report = boxReportedValues(b.State.Conversation)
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
	if got["builder"].State.Kind != chatui.StateWaitingPermission || got["builder"].WaitState.Kind != chatui.StateWaitingPermission {
		t.Fatalf("the wait is the box's own report: %+v", got["builder"].State)
	}
	if l := got["unproven"].Launch; l != (chatui.LaunchIdentity{}) || got["unproven"].WaitState.Kind != "" {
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

// box.inventory reads one named box, or the whole space; a bad name or a
// second name is refused. Full session for a box outside the room uses the
// one-box form.
func TestBoxInventoryViewReadsOneNamedBox(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := account.New("default", "default").Save(); err != nil {
		t.Fatal(err)
	}
	stubStoppedSpaceResolver(t)
	for _, name := range []string{"one", "two"} {
		cfg := copySourceConfig(t, canonicalTempDir(t))
		cfg.Name = name
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
	}
	read := func(args ...string) ([]controllerBoxView, error) {
		var out bytes.Buffer
		if _, err := runControllerView(t.Context(), controller.Request{Method: "box.inventory", Space: defaultSpaceName, Args: args}, &out); err != nil {
			return nil, err
		}
		var view []controllerBoxView
		err := json.Unmarshal(out.Bytes(), &view)
		return view, err
	}
	if all, err := read(); err != nil || len(all) != 2 {
		t.Fatalf("whole space: %d %v", len(all), err)
	}
	if one, err := read("two"); err != nil || len(one) != 1 || one[0].State.Name != "two" || one[0].Config == nil {
		t.Fatalf("one box: %+v %v", one, err)
	}
	if gone, err := read("three"); err != nil || len(gone) != 1 || gone[0].Config != nil {
		t.Fatalf("a missing box is listed without a declaration: %+v %v", gone, err)
	}
	for _, args := range [][]string{{"../one"}, {"one", "two"}} {
		if _, err := read(args...); err == nil {
			t.Fatalf("%v accepted", args)
		}
	}
}

// A box read the controller answered while its engine could not list the
// boxes is a failed read: the rows stay and grey (archyAstra's S3 control).
func TestChatInventoryEngineFailureIsAFailedRead(t *testing.T) {
	h := runtimeHeader()
	h.DiskID = outsideDisk
	s := &chatSession{ctx: t.Context(), header: h}
	cfg := &agentbox.Config{Name: "builder", Agent: "codex"}
	boxes := []boxstate.Box{{Name: "builder", Config: cfg, Runtime: boxstate.RuntimeUnavailable, State: boxstate.DisplayUnavailable, Reasons: []boxstate.Reason{{Code: boxstate.ReasonRuntimeProbeFailed, Message: "engine unavailable"}}}}
	msg := s.loadAgents(func(ctx context.Context) ([]controllerBoxView, error) { return boxInventoryView(ctx, boxes), nil }).(chatui.AgentsMsg)
	if msg.Err == nil || !strings.Contains(msg.Err.Error(), "engine unavailable") || msg.Outside != nil || msg.Session != chatSessionKey(h) {
		t.Fatalf("engine failure: %+v", msg)
	}
}

// A read finished under the earlier session and delivered after a reconnect
// has no effect: no row and no screen (archyAstra's S3 control; the view is
// given its session as runChatView and sessionUpdate give it).
func TestChatInventoryOfAnEarlierSessionIsDropped(t *testing.T) {
	header := runtimeHeader()
	header.DiskID = outsideDisk
	header.SelfAccount = "mhuman"
	s := &chatSession{ctx: t.Context(), header: header}
	box := waitingBox(&agentbox.Config{Name: "builder", Agent: "codex"}, "3@t")
	read := func(context.Context) ([]controllerBoxView, error) { return []controllerBoxView{box}, nil }
	pending := s.loadAgents(read)
	if pending == nil {
		t.Fatal("expected a result")
	}
	shown := 0
	var last chatui.PeekRequest
	room := chatui.YourCallOptions{Scope: "room\x00mhuman", Room: "room"}
	ids, _ := chatIdentities(header)
	m := chatui.New(chatui.Options{Channel: "#space", Nick: "human", Account: "mhuman", Identities: ids, YourCall: room, Session: chatSessionKey(header),
		Peek: func(p chatui.PeekRequest) chatui.PeekHandle { last = p; shown++; return nil }})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.OpenView("on-you")
	m.Update(s.loadAgents(read))
	if shown != 1 || last.Launch.Box != "builder" {
		t.Fatalf("current session preview: %d, %+v", shown, last)
	}
	header.RoomID = "another-room"
	header.DiskID = strings.Repeat("e", 32)
	s.header = header
	newRoom := chatui.YourCallOptions{Scope: "another-room\x00mhuman", Room: header.RoomID}
	m.Update(chatui.SessionMsg{Nick: "human", Account: header.SelfAccount, YourCall: &newRoom, Identities: ids, Session: chatSessionKey(header)})
	m.Update(pending)
	m.Update(chatui.AgentsMsg{Err: errors.New("late failure"), Session: pending.(chatui.AgentsMsg).Session})
	if shown != 1 || strings.Contains(m.View().Content, "late failure") || strings.Contains(m.View().Content, "builder") {
		t.Fatalf("an earlier session's read took effect: previews %d (disk %s)\n%s", shown, last.Launch.Disk, m.View().Content)
	}
	if fresh := s.loadAgents(read); fresh.(chatui.AgentsMsg).Session != chatSessionKey(header) {
		t.Fatal("a fresh read is not tagged with the new session")
	}
}

// Full session reads the one box again from the disk its row was read
// from; a failed or moved read is said as such.
func TestChatResolveOutsideBoxReadsThatBoxOnItsDisk(t *testing.T) {
	s := &chatSession{ctx: t.Context(), target: controllerTarget{Space: "work"}, header: chatstream.Header{Bootstrap: managedchat.Bootstrap{DiskID: outsideDisk}}}
	previous := chatInventoryBootstrap
	t.Cleanup(func() { chatInventoryBootstrap = previous })
	chatInventoryBootstrap = func(context.Context, string) (*spaceconfig.Bootstrap, error) {
		return &spaceconfig.Bootstrap{Name: "work", DiskID: strings.Repeat("e", 32)}, nil
	}
	msg := s.resolveOutsideBox("builder", outsideDisk).(chatui.AttachTargetMsg)
	if msg.Err == nil || !strings.Contains(msg.Err.Error(), "another disk") {
		t.Fatalf("another disk: %+v", msg)
	}
	chatInventoryBootstrap = func(context.Context, string) (*spaceconfig.Bootstrap, error) {
		return nil, errors.New("controller unavailable")
	}
	if msg := s.resolveOutsideBox("builder", outsideDisk).(chatui.AttachTargetMsg); msg.Err == nil || !strings.Contains(msg.Err.Error(), "controller unavailable") {
		t.Fatalf("a failed read: %+v", msg)
	}
	// The same disk: one box.inventory read of that box alone; its launch
	// is the target, a replacement is answered as the session running now.
	chatInventoryBootstrap = func(context.Context, string) (*spaceconfig.Bootstrap, error) {
		return &spaceconfig.Bootstrap{Name: "work", DiskID: outsideDisk}, nil
	}
	previousCall := chatInventoryCall
	t.Cleanup(func() { chatInventoryCall = previousCall })
	var calls [][]string
	holder := "3@t"
	chatInventoryCall = func(_ context.Context, _ *spaceconfig.Bootstrap, method string, args []string, _ map[string][]string, dst any, _ io.Writer) error {
		calls = append(calls, append([]string{method}, args...))
		*dst.(*[]controllerBoxView) = []controllerBoxView{waitingBox(&agentbox.Config{Name: "builder", ID: "decl", Agent: "codex"}, holder)}
		return nil
	}
	msg = s.resolveOutsideBox("builder", outsideDisk).(chatui.AttachTargetMsg)
	if msg.Err != nil || msg.Target.Running != (chatui.LaunchIdentity{BoxID: "decl", Generation: 3, Holder: "3@t", Box: "builder", Disk: outsideDisk}) || msg.Target.State != "running" {
		t.Fatalf("the same session: %+v", msg)
	}
	if !slices.Equal(calls[0], []string{"box.inventory", "builder"}) {
		t.Fatalf("the read: %v", calls)
	}
	holder = "4@t"
	if msg := s.resolveOutsideBox("builder", outsideDisk).(chatui.AttachTargetMsg); msg.Err != nil || msg.Target.Running.Holder != "4@t" {
		t.Fatalf("a replacement is the session running now: %+v", msg)
	}
	// The engine could not list the boxes: a failed read, not a stopped box.
	chatInventoryCall = func(_ context.Context, _ *spaceconfig.Bootstrap, _ string, _ []string, _ map[string][]string, dst any, _ io.Writer) error {
		*dst.(*[]controllerBoxView) = []controllerBoxView{{Config: &agentbox.Config{Name: "builder"}, State: boxstate.Box{Name: "builder", Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeUnavailable, Reasons: []boxstate.Reason{{Code: boxstate.ReasonRuntimeProbeFailed, Message: "engine unavailable"}}}}}
		return nil
	}
	if msg := s.resolveOutsideBox("builder", outsideDisk).(chatui.AttachTargetMsg); msg.Err == nil || !strings.Contains(msg.Err.Error(), "engine unavailable") {
		t.Fatalf("engine failure: %+v", msg)
	}
}

// Offered with the S3 review (archyFable): the final admission of an attach
// to a box outside the room, through the command's own validation. After the
// disk and the declaration ID, the launch and the holder must be the row's,
// and a change is told in the chat's words; a membership attach that also
// carries the outside guards is refused.
func TestChatAttachOutsideChecksTheSession(t *testing.T) {
	if os.Getenv("YOLOCTL_TEST_CHAT_OUTSIDE_SESSION") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestChatAttachOutsideChecksTheSession$")
		cmd.Env = append(os.Environ(), "YOLOCTL_TEST_CHAT_OUTSIDE_SESSION=1")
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
	current := exactBox(3, exactHolder, exactHolder)
	current.Name, current.Config = "builder", &agentbox.Config{Name: "builder", ID: id}
	previous := resolveChatSessionBox
	t.Cleanup(func() { resolveChatSessionBox = previous })
	resolveChatSessionBox = func(context.Context, string, string) (boxstate.Box, error) { return current, nil }
	const room = "0123456789abcdef0123456789abcdef"
	for _, c := range []struct {
		name  string
		flags map[string]string
		want  error  // nil with text "" admits
		text  string // a refusal's words, when it is no sentinel
	}{
		{"the row's session", map[string]string{"chat-disk-id": outsideDisk, "chat-declaration-id": id, "chat-generation": "3", "chat-holder": exactHolder}, nil, ""},
		{"the row's session, a box with no declaration ID then", map[string]string{"chat-disk-id": outsideDisk, "chat-generation": "3", "chat-holder": exactHolder}, nil, ""},
		{"another holder now", map[string]string{"chat-disk-id": outsideDisk, "chat-declaration-id": id, "chat-generation": "3", "chat-holder": "old-holder"}, errChatSessionChanged, ""},
		{"another launch now", map[string]string{"chat-disk-id": outsideDisk, "chat-declaration-id": id, "chat-generation": "2", "chat-holder": exactHolder}, errChatSessionChanged, ""},
		{"a membership and the outside guards", map[string]string{"chat-room-id": room, "chat-member-id": room, "chat-box-id": room, "chat-disk-id": outsideDisk, "chat-generation": "3", "chat-holder": exactHolder}, nil, "not both"},
	} {
		cmd := newAgentboxAttachCmd()
		cmd.SetContext(t.Context())
		for k, v := range c.flags {
			if err := cmd.Flags().Set(k, v); err != nil {
				t.Fatal(c.name, err)
			}
		}
		err := validateChatAttachCommand(cmd, "work", []string{"builder"})
		switch {
		case c.text != "":
			if err == nil || !strings.Contains(err.Error(), c.text) {
				t.Errorf("%s: %v, want a refusal saying %q", c.name, err, c.text)
			}
		case c.want == nil:
			if err != nil {
				t.Errorf("%s: refused: %v", c.name, err)
			}
		case !errors.Is(err, c.want):
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

// A catalog the view accepts moves the session's generation: the next read
// under it is current, a read queued under the earlier one is not
// (archyAstra's S3 r2 control: builder joins an open room).
func TestChatInventoryFollowsTheAcceptedCatalog(t *testing.T) {
	for _, test := range []struct {
		name       string
		deliverOld bool
		want       int
	}{
		{"next inventory is current", false, 1},
		{"queued previous inventory is stale", true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := runtimeHeader()
			h.DiskID = outsideDisk
			h.SelfAccount = "mhuman"
			ids, members := chatIdentities(h)
			session := &chatSession{ctx: t.Context(), header: h, members: members}
			var requests []chatui.PeekRequest
			model := chatui.New(chatui.Options{Channel: "#space", Nick: "human", Account: h.SelfAccount, Identities: ids, Session: chatSessionKey(h),
				Peek: func(p chatui.PeekRequest) chatui.PeekHandle { requests = append(requests, p); return nil }})
			model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
			model.OpenView("on-you")
			model.Update(chatCatalog(chatstream.Catalog{Header: h, RuntimeApplied: true}))
			box := waitingBox(&agentbox.Config{Name: "builder", ID: "box-builder", Agent: "codex"}, "3@t")
			read := func(context.Context) ([]controllerBoxView, error) { return []controllerBoxView{box}, nil }
			previous := session.loadAgents(read)
			h.Identities = slices.Clone(h.Identities)
			h.Generation++
			h.Identities = append(h.Identities, managedchat.BootstrapIdentity{ID: "m6", Account: "mbuilder", Name: "builder", Nick: "builder", BoxID: "box-builder", Role: "member"})
			if !session.adoptCatalogFor(nil, h) {
				t.Fatal("catalog refused by host")
			}
			model.Update(chatCatalog(chatstream.Catalog{Header: h, RuntimeApplied: true}))
			if test.deliverOld {
				model.Update(previous)
			} else {
				model.Update(session.loadAgents(read))
			}
			if len(requests) != test.want || (len(requests) == 1 && requests[0].Account != "mbuilder") {
				t.Fatalf("catalog accepted after builder joined, previews = %+v, want %d as current member", requests, test.want)
			}
		})
	}
}

// A reconnect names its new session in the one message it sends the view
// (archyFable's S3 r3 test), so the first box read made
// for that session applies at once; it does not wait for the new
// connection's first catalog.
func TestChatReconnectNamesTheSessionOfItsNextBoxRead(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	header := runtimeHeader()
	header.DiskID = outsideDisk
	header.SelfAccount = "mhuman"
	ids, members := chatIdentities(header)
	s := &chatSession{ctx: t.Context(), header: header, members: members}
	var requests []chatui.PeekRequest
	m := chatui.New(chatui.Options{Channel: "#space", Nick: "human", Account: header.SelfAccount, Identities: ids, Session: chatSessionKey(header),
		Peek: func(p chatui.PeekRequest) chatui.PeekHandle { requests = append(requests, p); return nil }})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.OpenView("on-you")
	// The room moved on while the view was away: the reconnect's header has
	// a later generation, so its session is a new one.
	next := header
	next.Generation++
	s2Switch(m, s, next)
	box := waitingBox(&agentbox.Config{Name: "builder", ID: "box-builder", Agent: "codex"}, "3@t")
	m.Update(s.loadAgents(func(context.Context) ([]controllerBoxView, error) { return []controllerBoxView{box}, nil }))
	if len(requests) != 1 || requests[0].Launch.Box != "builder" {
		t.Fatalf("the first box read after a reconnect was not applied: previews %d", len(requests))
	}
}

// A reconnect to a replacement room starts its catalogs afresh: the new
// room's lower generations are accepted, the next read after a box joins is
// current, and one queued before is dropped; the old room's late catalog and
// the new room's older one are ignored (archyAstra's S3 r3 control).
func TestChatInventoryAfterARoomReplacement(t *testing.T) {
	for _, test := range []struct {
		name       string
		deliverOld bool
		want       int
	}{
		{"next inventory is current", false, 1},
		{"queued previous inventory is stale", true, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("YOLOCTL_HOME", t.TempDir())
			h := runtimeHeader()
			h.RoomID = managedchat.NewID()
			h.DiskID = outsideDisk
			h.SelfAccount = "mhuman"
			h.Generation = 12
			ids, members := chatIdentities(h)
			session := &chatSession{ctx: t.Context(), header: h, members: members}
			var requests []chatui.PeekRequest
			model := chatui.New(chatui.Options{Channel: "#space", Nick: "human", Account: h.SelfAccount, Identities: ids, Session: chatSessionKey(h), YourCall: chatYourCall(h),
				Peek: func(p chatui.PeekRequest) chatui.PeekHandle { requests = append(requests, p); return nil }})
			model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
			model.OpenView("on-you")
			catalog := func(header chatstream.Header, link uint64) {
				model.Update(chatCatalog(chatstream.Catalog{Header: header, RuntimeApplied: true, Read: chatstream.CatalogRead{Link: link}}))
			}
			model.Update(chatui.RefreshLinkMsg{Link: 1})
			catalog(h, 1)
			oldRoom := h
			h.RoomID = managedchat.NewID()
			h.Generation = 4
			session.header = h
			model.Update(session.sessionUpdate(h, ids))
			model.Update(chatui.RefreshLinkMsg{Link: 2})
			catalog(h, 2)
			box := waitingBox(&agentbox.Config{Name: "builder", ID: "box-builder", Agent: "codex"}, "3@t")
			read := func(context.Context) ([]controllerBoxView, error) { return []controllerBoxView{box}, nil }
			beforeJoin := h
			previous := session.loadAgents(read)
			h.Identities = slices.Clone(h.Identities)
			h.Generation++
			h.Identities = append(h.Identities, managedchat.BootstrapIdentity{ID: "m6", Account: "mbuilder", Name: "builder", Nick: "builder", BoxID: "box-builder", Role: "member"})
			if !session.adoptCatalogFor(nil, h) {
				t.Fatal("catalog refused by host")
			}
			catalog(h, 2)
			catalog(oldRoom, 1)
			catalog(beforeJoin, 2)
			if test.deliverOld {
				model.Update(previous)
			} else {
				model.Update(session.loadAgents(read))
			}
			if len(requests) != test.want || (len(requests) == 1 && requests[0].Account != "mbuilder") {
				t.Fatalf("catalog accepted after builder joined, previews = %+v, want %d as current member", requests, test.want)
			}
		})
	}
}
