package main

import (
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

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

// The check just before the stop reads the box again and gets a new config.
// Its client read must use the same client store as the first one.
func TestNewSessionStopCheckReadsTheSameClient(t *testing.T) {
	const child = "YOLOCTL_TEST_NEW_SESSION_STOP_CHECK_CHILD"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestNewSessionStopCheckReadsTheSameClient$")
		cmd.Env = append(os.Environ(), child+"=1", "XDG_CONFIG_HOME="+t.TempDir())
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native new-session fixture: %v\n%s", err, output)
		}
		return
	}
	f := newEnrolledBoxFixture(t, "codex", "main")
	spaceenv.UseCatalogSnapshot(filepath.Join(f.store.Disk, "catalogs"))
	if err := os.Mkdir(filepath.Join(f.store.Disk, ".controller"), 0700); err != nil {
		t.Fatal(err)
	}
	f.inspect(f.target.Run, true)
	account, err := managedchat.AuthAccount(f.target.MemberID)
	if err != nil {
		t.Fatal(err)
	}
	const generation = 3
	previousResolver, previousExec := newBoxStateResolver, managedChatNativeExec
	t.Cleanup(func() { newBoxStateResolver, managedChatNativeExec = previousResolver, previousExec })
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListContainers: func(context.Context, string) ([]container.Container, error) {
				return []container.Container{{Name: f.cfg.Name, ID: f.target.Run.ID, Status: "Up"}}, nil
			},
			ProbeSession: func(context.Context, string, string, bool) boxstate.SessionInfo {
				return boxstate.SessionInfo{State: boxstate.SessionRunning, Holder: exactHolder}
			},
			Conversation: func(context.Context, boxstate.Box) *agentsession.Status {
				return exactBox(generation, exactHolder, exactHolder).Conversation
			},
		}
	}
	var stores []string
	managedChatNativeExec = func(_ context.Context, name string, argv []string, _ *os.File, out, _ io.Writer) error {
		if name != f.cfg.Name || len(argv) != 6 || !slices.Equal(argv[:2], []string{"/usr/local/bin/airc", "--state-dir"}) ||
			!slices.Equal(argv[3:], []string{"status", "--", "space"}) {
			t.Fatalf("wrong client read: %s %q", name, argv)
		}
		stores = append(stores, argv[2])
		if argv[2] == "" {
			return errors.New("exit status 2") // what airc answers to an empty state directory
		}
		_, err := io.WriteString(out, "connected; worker("+account+"); epoch=fixture; unread=0\n"+
			"delivery: unused\nwaiter: none\ndelivery consumer: none\n")
		return err
	}
	focus := uint64(0)
	raw, err := json.Marshal(newSessionRestartTarget{BoxID: f.cfg.ID, Generation: generation, Holder: exactHolder,
		Enrollment: f.target.MemberID, ForegroundID: "7c9e6679-7425-40de-944b-e07fc1f90ae7", LastNonFocus: &focus, Wake: chatWakeForRole("")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, admission, err := requireNewSessionRestart(t.Context(), container.New(f.store.Space), f.store.Space, f.cfg.Name, string(raw),
		sessionStartOptions{Override: agentbox.AgentSessionNew})
	if err != nil {
		t.Fatalf("first read: %v", err)
	}
	// No holder listens here, so the check ends at the screen read that
	// follows the second client read.
	if err := admission.check(ctx); err == nil || !strings.Contains(err.Error(), "could not recheck the selected holder") {
		t.Fatalf("stop check did not pass its client read: %v", err)
	}
	if len(stores) != 2 || stores[0] != stores[1] || !strings.HasPrefix(stores[0], managedchat.ClientDataMount+"/") {
		t.Fatalf("client reads used the stores %q", stores)
	}
}
