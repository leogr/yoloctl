package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"gopkg.in/yaml.v3"
)

// enrolledBoxFixture is one enrolled box on a native test disk, with an
// inspect that answers from a file. Its caller runs in a child process: the
// native space context stays configured.
type enrolledBoxFixture struct {
	store  managedchat.Store
	cfg    *agentbox.Config
	room   *managedchat.Room
	target chatConnectTarget
	// inspect sets what the engine reports for the box.
	inspect func(run container.Run, running bool)
	// unexpected records every engine command besides inspection.
	unexpected string
}

func newEnrolledBoxFixture(t *testing.T, agent, account string) enrolledBoxFixture {
	t.Helper()
	store, inventory := roomRuntimeFixture(t)
	store.Space = "work"
	cfg := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "worker", ID: managedchat.NewID(), Space: store.Space,
		Agent: agent, Account: account, Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir()}
	inventory.Declarations[cfg.Name] = cfg.ID
	if err := os.Mkdir(filepath.Join(store.Disk, "config", "accounts"), 0700); err != nil {
		t.Fatal(err)
	}
	manifest, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(store.Disk, "config/boxes/worker.yaml", manifest, 0600); err != nil {
		t.Fatal(err)
	}
	room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	box := managedchat.Box{Name: cfg.Name, ID: cfg.ID}
	room, err = store.Enroll(box, room.Generation, inventory)
	if err != nil {
		t.Fatal(err)
	}
	projection, err := store.ParticipantProjection(box, false)
	if err != nil {
		t.Fatal(err)
	}
	folders, err := store.ReadParticipantFolders(box)
	if err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: store.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"),
		UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	mounts := make([]map[string]any, 0, len(projection.Binds)+2)
	for _, bind := range projection.Binds {
		mounts = append(mounts, map[string]any{"Source": bind.Source, "Destination": bind.Target, "RW": !bind.ReadOnly})
	}
	for _, leaf := range []struct {
		folder, target string
		write          bool
	}{
		{managedchat.MemberDataFolder, managedchat.MemberDataMount, false}, {managedchat.ClientDataFolder, managedchat.ClientDataMount, true},
	} {
		rel, err := layout.BoxDataLeafRelative(cfg.Name, leaf.folder)
		if err != nil {
			t.Fatal(err)
		}
		mounts = append(mounts, map[string]any{"Source": filepath.Join(store.Disk, rel), "Destination": leaf.target, "RW": leaf.write})
	}
	target := chatConnectTarget{Space: store.Space, DiskID: store.DiskID, RoomID: room.ID, MemberID: room.Members[0].ID,
		Box: box.Name, BoxID: box.ID, State: boxstate.RuntimeRunning,
		Run: container.Run{ID: strings.Repeat("a", 64), PID: 321, StartedAt: "2026-12-15T12:00:00Z"}}
	labels := map[string]string{agentbox.LabelAgentbox: cfg.Name, agentbox.LabelSpace: cfg.Space,
		managedchat.LayoutLabel: managedchat.FixedLayout, managedchat.RoomLabel: room.ID, managedchat.BoxLabel: box.ID,
		managedchat.DiskLabel: store.DiskID, managedchat.IncarnationLabel: managedchat.NewID(),
		managedchat.MemberInodeLabel: strconv.FormatUint(folders.Member, 10), managedchat.ClientInodeLabel: strconv.FormatUint(folders.Client, 10)}
	bin := t.TempDir()
	inspection, unexpected := filepath.Join(bin, "inspection.json"), filepath.Join(bin, "unexpected")
	t.Setenv("YOLOCTL_CONNECT_TEST_INSPECTION", inspection)
	t.Setenv("YOLOCTL_CONNECT_TEST_UNEXPECTED", unexpected)
	spy := `#!/bin/sh
if [ "$1 $2 $3" = "inspect --type container" ]; then exec /bin/cat "$YOLOCTL_CONNECT_TEST_INSPECTION"; fi
printf '%s\n' "$*" >> "$YOLOCTL_CONNECT_TEST_UNEXPECTED"
exit 91
`
	if err := os.WriteFile(filepath.Join(bin, "nerdctl"), []byte(spy), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	inspect := func(run container.Run, running bool) {
		t.Helper()
		status := "running"
		if !running {
			status = "exited"
		}
		raw, err := json.Marshal([]any{map[string]any{"Id": run.ID, "Name": cfg.Name,
			"State":  map[string]any{"Status": status, "Running": running, "Pid": run.PID, "StartedAt": run.StartedAt},
			"Config": map[string]any{"Labels": labels}, "Mounts": mounts}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(inspection, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return enrolledBoxFixture{store: store, cfg: cfg, room: room, target: target, inspect: inspect, unexpected: unexpected}
}

func TestChatEnrollmentConnectWorkerRetainsTheOriginalTarget(t *testing.T) {
	const child = "YOLOCTL_TEST_ENROLLED_CONNECT_WORKER_CHILD"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChatEnrollmentConnectWorkerRetainsTheOriginalTarget$")
		cmd.Env = append(os.Environ(), child+"=1")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native connect worker fixture: %v\n%s", err, output)
		}
		return
	}
	f := newEnrolledBoxFixture(t, "none", "none")
	store, room, target, inspect, unexpected := f.store, f.room, f.target, f.inspect, f.unexpected
	box := managedchat.Box{Name: f.cfg.Name, ID: f.cfg.ID}
	previousResolver, previousServer, previousExec := newBoxStateResolver, requireChatParticipationServerFn, managedChatNativeExec
	t.Cleanup(func() {
		newBoxStateResolver, requireChatParticipationServerFn, managedChatNativeExec = previousResolver, previousServer, previousExec
	})
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{ListContainers: func(context.Context, string) ([]container.Container, error) {
			return []container.Container{{Name: box.Name, ID: target.Run.ID, Status: "Up"}}, nil
		}}
	}
	requireChatParticipationServerFn = func(context.Context, managedchat.Store, *managedchat.Room, []boxstate.Box) error { return nil }
	request := chatParticipationRequest{Box: box.Name, Client: "space", Expected: &target}
	for _, tc := range []struct {
		name                                   string
		restart, stopAfterProbe, replaceMember bool
		probes, connects, effects              int
	}{
		{name: "unchanged", probes: 1, connects: 1, effects: 1},
		{name: "same ID restart", restart: true},
		{name: "stop between feature probe and connect", stopAfterProbe: true, probes: 1, effects: 1},
		{name: "replacement member", replaceMember: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := target.Run
			if tc.restart {
				run.PID++
				run.StartedAt = "2026-12-15T12:01:00Z"
			}
			inspect(run, true)
			current := *room
			if tc.replaceMember {
				current.Members = append([]managedchat.Member(nil), room.Members...)
				current.Members[0].ID = managedchat.NewID()
			}
			var probes, connects, effects int
			managedChatNativeExec = func(_ context.Context, name string, argv []string, _ *os.File, out, _ io.Writer) error {
				if name != box.Name || len(argv) < 2 || argv[0] != "/usr/local/bin/airc" {
					t.Fatalf("wrong confined participant command: %s %v", name, argv)
				}
				switch argv[1] {
				case "features":
					probes++
					if tc.stopAfterProbe {
						stopped := run
						stopped.PID = 0
						inspect(stopped, false)
					}
					_, err := io.WriteString(out, `{"protocol":1,"features":["client-unix","named-multiline","client-presence"]}`)
					return err
				case "connect":
					connects++
					return nil
				default:
					t.Fatalf("unexpected participant operation: %v", argv)
					return nil
				}
			}
			result, err := applyChatParticipation(t.Context(), store.Space, store, &current, request, "connect", io.Discard, func(member managedchat.Member) error {
				effects++
				if member.ID != target.MemberID {
					t.Fatalf("worker selected a different member: %s", member.ID)
				}
				return nil
			})
			if tc.connects == 1 {
				if err != nil || result.MemberID != target.MemberID || result.Client != "space" {
					t.Fatalf("exact original run did not connect: %+v, %v", result, err)
				}
			} else {
				var changed chatEnrollmentTargetChanged
				if !errors.As(err, &changed) {
					t.Fatalf("changed target produced %v", err)
				}
			}
			if probes != tc.probes || connects != tc.connects || effects != tc.effects {
				t.Fatalf("got %d probes, %d connects and %d effect admissions", probes, connects, effects)
			}
		})
	}
	if raw, err := os.ReadFile(unexpected); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("participant issued an engine command besides inspection: %q, %v", raw, err)
	}
}
