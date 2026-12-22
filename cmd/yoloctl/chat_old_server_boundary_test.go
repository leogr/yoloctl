package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

const oldServerBoundaryChild = "YOLOCTL_TEST_OLD_SERVER_BOUNDARY"

// The old server box of a dormant room that still has to move, matched by
// its reservation (name and declaration ID), gets the one remedy from save,
// start, restart and recreate before any prompt or effect, and inspect
// carries it for the host's offer. Another agentless box with the same argv
// stays ordinary. The native controller runs in a child process.
func TestOldChatServerGetsTheOneRemedyAtTheBoxBoundary(t *testing.T) {
	if os.Getenv(oldServerBoundaryChild) != "" {
		oldServerBoundaryNative(t)
		return
	}
	runNativeChild(t, "TestOldChatServerGetsTheOneRemedyAtTheBoxBoundary", oldServerBoundaryChild)
}

func oldServerBoundaryNative(t *testing.T) {
	store, inventory := nativeChatFenceSpace(t)
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, Human: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	room.RuntimeEnabled = false // dormant: the projection never matches it
	room = rewriteLegacyRoom(t, store, room)
	if room.RuntimeEnabled || !legacychat.Is(room) {
		t.Fatalf("fixture room %+v", room)
	}
	path := writeLegacyServerDeclaration(t, "work", room)
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := store.VerifiedManifest()
	if err != nil {
		t.Fatal(err)
	}
	relay := &agentbox.Config{Name: "relay", Space: "work", ID: agentbox.NewIdentity(), Agent: "none", Account: "none",
		Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), SessionCommand: agentbox.ChatServerCommand()}
	if err := relay.Save(); err != nil {
		t.Fatalf("an unrelated box with the server argv was refused: %v", err)
	}
	oldLock := lockSessionBoxFn
	t.Cleanup(func() { lockSessionBoxFn = oldLock })
	lockSessionBoxFn = func(string, string) (*agentsession.BoxLock, error) { return &agentsession.BoxLock{}, nil }
	want := legacychat.Remedy("work")
	teardown := installStopAgentboxRuntimeHooks(t, nil)

	run := func(newCmd func() *cobra.Command, stdin string, args ...string) (string, error) {
		cmd := newCmd()
		var out bytes.Buffer
		cmd.SetArgs(args)
		cmd.SetIn(strings.NewReader(stdin))
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		err := cmd.ExecuteContext(t.Context())
		return out.String(), err
	}
	for name, tc := range map[string]struct {
		newCmd func() *cobra.Command
		args   []string
	}{
		"detached start":   {newAgentboxStartCmd, []string{room.Server.Name, "--space", "work", "--no-attach"}},
		"restart":          {newAgentboxRestartCmd, []string{room.Server.Name, "--space", "work", "--no-attach"}},
		"workload restart": {newAgentboxRestartCmd, []string{room.Server.Name, "--space", "work", "--no-attach", "--" + startWorkloadFlag}},
		"recreate":         {newAgentboxRecreateCmd, []string{room.Server.Name, "--space", "work", "--no-attach"}},
	} {
		out, err := run(tc.newCmd, "y\n", tc.args...)
		if err == nil || err.Error() != want || strings.Contains(out, "[y/N]") || len(*teardown) != 0 {
			t.Fatalf("%s: %v, teardown %v\n%s", name, err, *teardown, out)
		}
	}
	cfg, err := agentbox.Load("work", room.Server.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Save(); err == nil || err.Error() != want {
		t.Fatalf("save of the dormant old server: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, saved) {
		t.Fatalf("the old server declaration changed: %v", err)
	}
	if got, err := store.VerifiedManifest(); err != nil || !bytes.Equal(got, manifest) {
		t.Fatalf("the room changed: %v", err)
	}
	report := buildInspectReport(t.Context(), "work", room.Server.Name, boxstate.Box{Name: room.Server.Name, Space: "work", Declaration: boxstate.DeclarationDeclared, Config: cfg})
	if report.Identity.ChatMove != want {
		t.Fatalf("inspect of the old server: %q", report.Identity.ChatMove)
	}

	// Its programs are older too, but its recreate refuses: a refused restart
	// and an inspect add no recreation advice. A participant on the same
	// programs, and another box that reuses the server's label, still get it.
	launcher, older := boxLauncherFn, olderProgramSetFn
	t.Cleanup(func() { boxLauncherFn, olderProgramSetFn = launcher, older })
	boxLauncherFn = func(context.Context, *container.Client, string, *container.Details) (agentbox.LauncherSupport, error) {
		return agentbox.LauncherSupport{}, nil
	}
	olderProgramSetFn = func(*container.Details) bool { return true }
	for _, tc := range []struct {
		name, role string
		advised    bool
	}{{room.Server.Name, "server", false}, {"relay", "server", true}, {"relay", "member", true}, {"relay", "", true}} {
		details := &container.Details{Name: tc.name, Labels: map[string]string{managedchat.RoleLabel: tc.role}}
		got := commandStartModeWarning(t.Context(), container.New("work"), "work", tc.name, details)
		if advised := got == agentbox.RecreateWarning("work", tc.name); advised != tc.advised || !advised && got != "" {
			t.Errorf("%s with role %q: %q", tc.name, tc.role, got)
		}
	}

	// The same argv on another identity is an ordinary workload.
	if err := agentbox.RequireNotOldChatServer(relay); err != nil {
		t.Fatalf("an unrelated box with the server argv: %v", err)
	}
	if err := restartableWorkload(relay, "work"); err != nil {
		t.Fatalf("an unrelated workload with the server argv cannot restart: %v", err)
	}
	if report := buildInspectReport(t.Context(), "work", "relay", boxstate.Box{Name: "relay", Space: "work", Declaration: boxstate.DeclarationDeclared, Config: relay}); report.Identity.ChatMove != "" {
		t.Fatalf("inspect of an unrelated box: %q", report.Identity.ChatMove)
	}
}
