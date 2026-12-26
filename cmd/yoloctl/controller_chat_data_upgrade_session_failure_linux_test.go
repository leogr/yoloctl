package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
)

type participantApplier struct {
	fakeManagedInner
	create func(context.Context, *agentbox.Config) error
}

func (a *participantApplier) Create(ctx context.Context, cfg *agentbox.Config, _ []byte) error {
	return a.create(ctx, cfg)
}

// Two running participants were approved for one chat data migration and their
// old containers are already retired. When the first one's agent cannot start
// (an expired login, for example), its replacement is done, so the second one
// must still get its replacement and its agent. The same holds when the first
// one's shared folder is missing: it gets no replacement. Any other error ends
// the migration at once and keeps the reason of the agent that did not start.
func TestChatDataUpgradeContinuesAfterOneAgentCannotStart(t *testing.T) {
	const child = "YOLOCTL_TEST_CHAT_UPGRADE_SESSION_FAILURE"
	scenario, isChild := os.LookupEnv(child)
	if !isChild {
		// The native controller context is process-wide.
		for _, name := range []string{"both start", "agent fails", "folder is gone", "replacement fails", "agent, then replacement fails"} {
			t.Run(name, func(t *testing.T) {
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChatDataUpgradeContinuesAfterOneAgentCannotStart$")
				cmd.Env = append(os.Environ(), child+"="+name)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
			})
		}
		return
	}
	names := []string{"coder", "writer"}
	store, inventory := roomRuntimeFixture(t)
	store.Space, store.DiskID = "work", strings.Repeat("d", 32)
	for _, dir := range []string{"config/accounts", "config/boxes", ".controller"} {
		if err := os.MkdirAll(filepath.Join(store.Disk, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: store.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"),
		UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	if err := account.New(store.Space, "fixture").Save(); err != nil {
		t.Fatal(err)
	}
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person", backend: managedchat.ServerBackendVM}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	plan := chatDataUpgradePlan{Disk: store.DiskID, Room: room.ID}
	for _, name := range names {
		cfg := &agentbox.Config{Name: name, ID: agentbox.NewIdentity(), Space: store.Space, Agent: "claude", Account: "fixture",
			Image: "local/agentbox:latest", Workdir: agentbox.NewEphemeralWorkdir(), Features: []string{"yolo.chat.skill"}}
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
		inventory.Declarations[name] = cfg.ID
		if room, err = store.Enroll(managedchat.Box{Name: name, ID: cfg.ID}, room.Generation, inventory); err != nil {
			t.Fatal(err)
		}
	}
	plan.RoomGeneration = room.Generation
	retirements := managedchat.UpgradeRetirements{Dir: t.TempDir()}
	for i, member := range room.Members {
		target := chatDataUpgradeTarget{Box: member.Name, BoxID: member.BoxID, Member: member.ID, Running: true, Retired: true,
			Run: container.Run{ID: strings.Repeat(string("ab"[i]), 64), StartedAt: "2026-12-10T00:00:00Z", PID: 41}}
		if err := retirements.Record(plan.retirement(target)); err != nil {
			t.Fatal(err)
		}
		plan.Targets = append(plan.Targets, target)
	}

	// No box has a container; the applier below stands for the allocation.
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for name, script := range map[string]string{
		"nerdctl":   "#!/bin/sh\ncase \"$1\" in ps) exit 0;; esac\necho 'no such container' >&2\nexit 1\n",
		"systemctl": "#!/bin/sh\nexit 3\n",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{ListContainers: func(context.Context, string) ([]container.Container, error) { return nil, nil }}
	}
	swapBinarySeams(t, false, false, func(context.Context, *container.Client) error { return nil })
	verifyChatDataUpgradeStorage = func(context.Context) error { return nil }
	preflightChatDataReplacement = func(context.Context, *container.Client, *agentbox.Config, []byte) error { return nil }
	preflightManagedReconcile = func(_ context.Context, _ *container.Client, cfg *agentbox.Config) (func(bool) error, error) {
		if scenario == "folder is gone" && cfg.Name == "coder" {
			return nil, container.RefuseFolder(&container.FolderError{Path: "/code/app"}, cfg.Space, cfg.Name, "workdir")
		}
		return nil, nil
	}
	connectStartedChatParticipantFn = func(context.Context, *agentbox.Config, io.Writer) {}
	var replaced, launched []string
	full := errors.New("no space left on device")
	managedReconcileRuntime = func(*container.Client, io.Writer) (agentbox.StateInspector, agentbox.Applier) {
		return fixedInspector{state: &agentbox.ActualState{}}, &participantApplier{create: func(_ context.Context, cfg *agentbox.Config) error {
			if scenario == "replacement fails" || scenario == "agent, then replacement fails" && cfg.Name == "writer" {
				return full
			}
			replaced = append(replaced, cfg.Name)
			return nil
		}}
	}
	expired := errors.New("provider credentials expired")
	startSessionWithoutAttachFn = func(_ context.Context, _ *container.Client, _, box string, _ io.Writer, _, _ bool, _ sessionStartOptions) error {
		launched = append(launched, box)
		if box == "coder" && strings.HasPrefix(scenario, "agent") {
			return expired
		}
		return nil
	}

	ctx := controller.WithEffectGate(held(t.Context()), func(context.Context, controller.EffectIntent) error { return nil })
	var notice bytes.Buffer
	notStarted, err := runChatDataUpgradeLocked(ctx, store.Space, chatDataUpgradeRequest{chatDataUpgradePlan: plan}, store, retirements, &notice)
	const reason = "The agent session for box coder was not launched. provider credentials expired"
	var wantReplaced []string
	var wantNotStarted []chatAgentNotStarted
	switch scenario {
	case "both start":
		wantReplaced = names
	case "agent fails":
		wantReplaced, wantNotStarted = names, []chatAgentNotStarted{{Box: "coder", Reason: reason}}
	case "folder is gone":
		wantReplaced, wantNotStarted = names[1:], []chatAgentNotStarted{{Box: "coder", Folder: true,
			Reason: "box coder: \"/code/app\" is unavailable in space work. Check that it's in place on the computer.\n  If you moved the project and the box still has the old path saved, update it for the next start with: yoloctl box edit coder --space work\n  If you replaced or restored the shared folder itself while the space was running, restart the space on the computer when it's safe to stop all its boxes: yoloctl space stop work && yoloctl space start work\n  Then run: yoloctl box start coder --space work"}}
	case "agent, then replacement fails":
		wantReplaced = names[:1]
	}
	stops := strings.HasSuffix(scenario, "replacement fails")
	if stops != errors.Is(err, full) || !stops && err != nil {
		t.Fatalf("migration error: %v", err)
	}
	if !slices.Equal(replaced, wantReplaced) || !slices.Equal(launched, wantReplaced) || !slices.Equal(notStarted, wantNotStarted) {
		t.Fatalf("replaced %v, started %v, not started %+v; want %v and %+v", replaced, launched, notStarted, wantReplaced, wantNotStarted)
	}
	if got := strings.Count(notice.String(), reason); stops && scenario != "replacement fails" != (got == 1) {
		t.Fatalf("the earlier reason is printed %d times before the error: %q", got, notice.String())
	}
}
