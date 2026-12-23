package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

const questionEnv = "YOLOCTL_TEST_QUESTION"

// askedCommand is a command that asks, on the terminal of this process.
func askedCommand(t *testing.T, scenario string) error {
	ctx, stop := commandSignalContext()
	defer stop()
	switch scenario {
	case "destroy": // asks on the host
		saveSpaceLookupFixture(t, "work")
		root := newClientRootCmd()
		root.SetArgs([]string{"space", "destroy", "work"})
		return root.ExecuteContext(ctx)
	case "recreate": // asks in the controller's worker, which gets the signal
		setupAgentStartFixture(t)
		cmd := newAgentboxRecreateCmd()
		cmd.SetArgs([]string{"coder", "--space", "default", "--no-attach"})
		return cmd.ExecuteContext(ctx)
	case "retry", "offered retry":
		return askedRetry(ctx, scenario)
	}
	cmd := &cobra.Command{Use: "start"}
	cmd.SetContext(ctx)
	effect := errors.New("went on after the question")
	old := &spaceVMReplacement{reason: "old", args: []string{"space", "recreate", "work"}}
	recreateCompatibleSpace = func(*cobra.Command, *spaceconfig.Bootstrap) error { return effect }
	switch scenario {
	case "install":
		home, bin, link := shellFixture(t)
		before := diskTree(t, home)
		err := installShellSteps(ctx, installOut{w: io.Discard}, bin, link, shellRequest{interactive: true, apply: true, completion: true, in: os.Stdin, prompt: os.Stderr})
		if !maps.Equal(before, diskTree(t, home)) {
			return effect
		}
		return err
	case "chat":
		return reviewTeamBoxSetup(cmd, controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, s controller.ClientIO) error {
			if req.Method != "box.create-team-preview" {
				return effect
			}
			return json.NewEncoder(s.Out).Encode(teamBoxReview{NeedsRoom: true, Declaration: "hash", Box: "worker"})
		}}, &controller.Request{Method: "box.create", Space: "work", Args: []string{"worker"}})
	case "channel":
		yes, err := confirmChannelModeChange(cmd, chatChannelSnapshot{
			Channels:      []managedchat.Channel{{ID: "c1", Name: "#dev"}},
			ChannelAccess: map[string]compactChatChannelAccess{"c1": {Mode: managedchat.ChannelClosed}},
		}, chatChannelRequest{ChannelID: "c1"})
		if yes {
			return effect
		}
		return err
	case "old VM":
		return offerSpaceVMRecreate(cmd, saveSpaceLookupFixture(t, "work"), &spaceVMCompatibilityError{Space: "work"})
	case "upgrade VM":
		_, _, err := askSpaceUpgradeVM(cmd, saveSpaceLookupFixture(t, "work"), old, spaceUpgradeVMResult{})
		return err
	case "upgrade chat data":
		boot := saveSpaceLookupFixture(t, "work")
		readRetainedChatInventory = func(context.Context, *retainedChatReader, *spaceconfig.Bootstrap, bool, chatDataUpgradePlan, io.Writer) (chatUpgradeInventory, error) {
			return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: boot.DiskID, Room: "room", RoomGeneration: 7, Targets: []chatDataUpgradeTarget{{Box: "worker"}}}}, nil
		}
		cmd.SetContext(context.WithValue(ctx, retainedChatInventoryKey{}, &retainedChatReader{}))
		_, err := prepareChatDataUpgrade(cmd, boot)
		dir, dirErr := layout.SpaceBundleDir(boot.Name)
		if _, statErr := os.Stat(filepath.Join(dir, chatDataUpgradeCheckpoint)); dirErr != nil || !errors.Is(statErr, os.ErrNotExist) {
			return effect
		}
		return err
	case "upgrade box": // the first answer is a yes, the second question gets the interrupt
		boxes := []boxstate.Box{upgradeTestBox("alpha", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent), upgradeTestBox("beta", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)}
		touched := func(name string) error {
			fmt.Println("TOUCHED", name)
			return effect
		}
		return runSpaceUpgrade(ctx, "test", spaceUpgradeOps{
			sessionRestartOffer: sessionRestartOffer{
				interactive: true, in: io.MultiReader(strings.NewReader("y\n"), os.Stdin), errw: os.Stderr,
				inventory: func(context.Context) ([]boxstate.Box, error) { return boxes, nil },
				drift: func(context.Context, []string) ([]boxDriftView, error) {
					return []boxDriftView{upgradeTestDrift(t, boxes[0], boxstate.DriftNeedsRecreate), upgradeTestDrift(t, boxes[1], boxstate.DriftNeedsRestart)}, nil
				},
				restart: func(_ context.Context, name, _ string, _ bool) error { return touched(name) },
			},
			room:     upgradeNoRoom,
			recreate: func(_ context.Context, row spaceUpgradeRow) error { return touched(row.box.Name) },
			stop: func(_ context.Context, target upgradeFinalStopTarget) (upgradeFinalStopResult, error) {
				return upgradeFinalStopResult{}, touched(target.Name)
			},
		})
	}
	return fmt.Errorf("unknown scenario %q", scenario)
}

func askedRetry(ctx context.Context, scenario string) error {
	calls, first := 0, ""
	target := controllerTarget{Space: "work", Call: func(_ context.Context, req controller.Request, s controller.ClientIO) error {
		if s.In != nil { // like the real client, which still reads when its request has ended
			go func() { _, _ = io.Copy(io.Discard, s.In) }()
		}
		if calls++; calls == 1 {
			first = req.ID
			return &controller.ImageInterrupted{JobID: "job-1", Retryable: true}
		}
		return fmt.Errorf("call %d, new ID %v", calls, req.ID != first)
	}}
	cmd := newAgentboxStartCmd()
	cmd.SetContext(ctx)
	if scenario == "offered retry" { // the recreation that a start may offer first
		return sendRecreate(cmd, target, "coder", false, false, "")
	}
	if err := cmd.Flags().Set("no-attach", "true"); err != nil {
		return err
	}
	return callControllerTerminal(cmd, target, controller.Request{ID: rand.Text(), Method: "box.start", Space: "work", Args: []string{"coder"}, Flags: map[string][]string{"no-attach": {"true"}}, Dash: -1})
}

// Ctrl+C or a signal at a yes/no question ends the command there. The
// answers keep their meaning.
func TestQuestionEndsWithItsCommand(t *testing.T) {
	if scenario := os.Getenv(questionEnv); scenario != "" {
		err := askedCommand(t, scenario)
		// A PTY read can stop between error lines. Publish completion last.
		fmt.Printf("status %d: %v\nCOMMAND-ENDED:\n", classifyError(err), err)
		return
	}
	const interrupted = "status 2: the shared image build was interrupted (job job-1)"
	for _, tc := range []struct {
		name, scenario, keys, want string
	}{
		{"destroy, Ctrl+C", "destroy", "\x03", "status 2: context canceled"},
		{"destroy, signal", "destroy", "", "status 2: context canceled"},
		{"destroy, Enter", "destroy", "\r", "status 1: destroy declined"},
		{"box recreate, signal", "recreate", "", "status 2: context canceled"},
		{"box recreate, Enter", "recreate", "\r", "status 1: "},
		{"retry, Ctrl+C", "retry", "\x03", interrupted + "\r\ncontext canceled"},
		{"retry, signal", "retry", "", interrupted + "\r\ncontext canceled"},
		{"retry, Enter", "retry", "\r", interrupted + "\r\n"},
		{"retry, y", "retry", "y\r", "status 2: call 2, new ID true"},
		{"offered retry, Ctrl+C", "offered retry", "\x03", interrupted + "\r\ncontext canceled"},
		{"offered retry, signal", "offered retry", "", interrupted + "\r\ncontext canceled"},
		{"offered retry, y", "offered retry", "y\r", "status 2: call 2, new ID true"},
		{"install, Ctrl+C", "install", "\x03", "status 2: context canceled"},
		{"first chat, Ctrl+C", "chat", "\x03", "status 2: context canceled"},
		{"open a channel, Ctrl+C", "channel", "\x03", "status 2: context canceled"},
		{"old VM, Ctrl+C", "old VM", "\x03", "status 2: context canceled"},
		{"upgrade VM, Ctrl+C", "upgrade VM", "\x03", "status 2: context canceled"},
		{"upgrade VM, signal", "upgrade VM", "", "status 2: context canceled"},
		{"upgrade chat data, Ctrl+C", "upgrade chat data", "\x03", "status 2: context canceled"},
		{"upgrade box, Ctrl+C", "upgrade box", "\x03", "status 2: Controller updated. Could not read the answer. context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := startOnTerminal(t, "-test.run=^TestQuestionEndsWithItsCommand$", questionEnv+"="+tc.scenario)
			asks := map[string]string{"chat": "Start managed chat for this space? [y/N] ", "channel": "Open #dev to the room? [y/N] ", "upgrade box": "box beta? [y/N]: "}[tc.scenario]
			if asks == "" {
				asks = "[y/N]: "
			}
			command.await(asks)
			if tc.keys == "" {
				command.signal(syscall.SIGTERM)
			} else {
				command.press(tc.keys)
			}
			command.await("COMMAND-ENDED:")
			command.await(tc.want)
			if _, after, _ := strings.Cut(command.shown(), asks); strings.Contains(after, "[y/N]") || strings.Contains(after, "TOUCHED") {
				t.Fatalf("went on: %q", after)
			}
		})
	}
}

// A question may be answered from a file, and by a pipe that stays open.
func TestQuestionReadsAnyInput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "answer")
	if err := os.WriteFile(path, []byte("yes"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{path: true, os.DevNull: false} {
		in, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		if yes, err := promptYesNo(t.Context(), "", in, io.Discard); err != nil || yes != want {
			t.Errorf("%s: %v, %v", name, yes, err)
		}
		_ = in.Close()
	}
	// An answer beyond the scanner's line limit never confirms anything.
	if yes, err := promptYesNo(t.Context(), "", strings.NewReader(strings.Repeat(" ", bufio.MaxScanTokenSize)+"yes\n"), io.Discard); yes || !errors.Is(err, bufio.ErrTooLong) {
		t.Errorf("a long line: %v, %v", yes, err)
	}
	in, answer := io.Pipe()
	defer func() { _ = answer.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if yes, err := promptYesNo(ctx, "", in, io.Discard); yes || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v, %v", yes, err)
	}
	if yes, err := promptYesNo(ctx, "", strings.NewReader("y\n"), io.Discard); yes || !errors.Is(err, context.Canceled) {
		t.Errorf("a late yes: %v, %v", yes, err)
	}
}
