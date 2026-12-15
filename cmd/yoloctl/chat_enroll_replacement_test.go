package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// The native worker's declaration and projection checks use real temporary
// files. The engine, transport and holder endpoints are fixture boundaries.
func TestChatEnrollConnectRecreateStartsTheReplacement(t *testing.T) {
	const isolated = "YOLOCTL_TEST_ENROLL_REPLACEMENT_NATIVE"
	if os.Getenv(isolated) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestChatEnrollConnectRecreateStartsTheReplacement$", "-test.v")
		cmd.Env = append(os.Environ(), isolated+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native enrollment fixture: %v\n%s", err, out)
		}
		return
	}
	store, inventory := roomRuntimeFixture(t)
	if store.UID == 0 {
		store.UID = 1000
	}
	if store.GID == 0 {
		store.GID = 1000
	}
	room, err := ensureManagedRoom(store, chatRuntimeRequest{DefaultHuman: "person"}, inventory)
	if err != nil {
		t.Fatal(err)
	}
	cfg := agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "peer", ID: agentbox.NewIdentity(), Space: "work",
		Agent: "pi", Account: "personal", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir("peer"), Features: []string{"yolo.chat.skill"}}
	disk := spaceenv.Context{Schema: 1, Space: cfg.Space, DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"),
		UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture"}
	if err := spaceenv.Configure(disk); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	manifest, err := layout.BoxPath(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(manifest), 0700); err != nil {
		t.Fatal(err)
	}
	declaration, err := yaml.Marshal(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, declaration, 0600); err != nil {
		t.Fatal(err)
	}

	retiredID := strings.Repeat("a", 64)
	replacement := container.Run{ID: strings.Repeat("b", 64), StartedAt: "2026-12-15T13:06:18.391398225Z", PID: 294}
	bin := t.TempDir()
	inspection := filepath.Join(bin, "replacement.json")
	t.Setenv("PATH", bin)
	t.Setenv("YOLOCTL_TEST_ENROLL_INSPECT", inspection)
	t.Setenv("YOLOCTL_TEST_ENROLL_REPLACEMENT", replacement.ID)
	// The fixture only accepts an inspection of the newly allocated ID.
	// The list still carries the retiring run with the same box name.
	if err := os.WriteFile(filepath.Join(bin, "nerdctl"), []byte(`#!/bin/sh
if [ "$#" = 2 ] && [ "$1" = inspect ] && [ "$2" = "$YOLOCTL_TEST_ENROLL_REPLACEMENT" ]; then
  exec /bin/cat "$YOLOCTL_TEST_ENROLL_INSPECT"
fi
exit 91
`), 0700); err != nil {
		t.Fatal(err)
	}
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: cfg.Space, Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) {
				return []container.Container{{Name: cfg.Name, ID: retiredID[:12], Status: "Exited (0)"}}, nil
			},
		}
	}
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	chatParticipationServerReady = func(context.Context, managedchat.Store, *managedchat.Room, []boxstate.Box) error {
		return nil
	}
	var events []string
	chatParticipationExec = func(ctx context.Context, cfg *agentbox.Config, argv []string, _ *os.File, out, _ io.Writer) error {
		if _, err := inspectSessionRun(ctx, container.New(cfg.Space), cfg.Name, "the fixture client action"); err != nil {
			return err
		}
		switch argv[1] {
		case "features":
			_, err := io.WriteString(out, `{"protocol":1,"features":["client-unix","named-multiline","client-presence"]}`)
			return err
		case "connect":
			if argv[len(argv)-1] != "space" {
				t.Fatalf("connected client %q", argv[len(argv)-1])
			}
			events = append(events, "connect replacement")
			return nil
		default:
			t.Fatalf("unexpected participant action %q", argv[1])
			return nil
		}
	}
	var holder container.Run
	startSessionWithoutAttachFn = func(ctx context.Context, c *container.Client, _, name string, _ io.Writer, noAutoupdate, _ bool) error {
		if !noAutoupdate || container.ExpectedRunsFrom(ctx).StartAllowed(name, "the fixture holder") == nil {
			t.Fatal("the enrollment follow-up could update or start a container")
		}
		details, err := inspectSessionRun(ctx, c, name, "the fixture holder")
		if err != nil {
			return err
		}
		holder = container.RunOf(details)
		events = append(events, "start replacement holder")
		return nil
	}
	startEnrolledAgentFn = func(ctx context.Context, _ *cobra.Command, target chatEnrollmentSessionTarget) error {
		worker := &cobra.Command{}
		worker.SetContext(context.WithValue(ctx, spaceHeldKey{}, func() bool { return true }))
		worker.SetErr(io.Discard)
		raw, err := json.Marshal(target)
		if err != nil {
			return err
		}
		return startBoundEnrollmentSession(worker, cfg.Space, cfg.Name, string(raw), true, true, false)
	}
	out, err := enrollConnectCLI(t, []string{cfg.Name, "--connect", "--client", "space", "--recreate", "--json"},
		func(ctx context.Context, _ *cobra.Command, method string, input, reply any) error {
			switch method {
			case "chat.enroll":
				request := input.(chatEnrollmentRequest)
				if !request.ExplicitConnect || !request.Recreate {
					t.Fatal("the CLI lost the recreate or connect intent")
				}
				inventory.Declarations[cfg.Name] = cfg.ID
				memberBox := managedchat.Box{Name: cfg.Name, ID: cfg.ID}
				room, err = store.Enroll(memberBox, room.Generation, inventory)
				if err != nil {
					return err
				}
				if _, err := store.Render(room); err != nil {
					return err
				}
				projection, err := store.Projection(memberBox)
				if err != nil {
					return err
				}
				writeEnrollmentRunInspection(t, inspection, cfg, projection, replacement, store.Disk)
				*reply.(*chatEnrollmentResponse) = chatEnrollmentResponse{Status: chatStatusFromRoom(room), SessionTarget: &chatEnrollmentSessionTarget{
					Space: cfg.Space, DiskID: room.DiskID, RoomID: room.ID, MemberID: projection.MemberID, BoxID: cfg.ID, Box: cfg.Name, Run: replacement,
				}}
				events = append(events, "allocate replacement")
			case "chat.connect":
				request := input.(chatParticipationRequest)
				current, err := store.Load()
				if err != nil {
					return err
				}
				result, err := applyChatParticipation(ctx, cfg.Space, store, current, request, "connect", io.Discard, func(managedchat.Member) error { return nil })
				if err != nil {
					return err
				}
				*reply.(*chatParticipationResult) = result
			default:
				t.Fatal(method)
			}
			return nil
		})
	if err != nil || holder != replacement || !reflect.DeepEqual(events, []string{"allocate replacement", "connect replacement", "start replacement holder"}) {
		t.Fatalf("combined enrollment: %v, events=%v, holder=%+v\n%s", err, events, holder, out.String())
	}
}

func writeEnrollmentRunInspection(t *testing.T, path string, cfg agentbox.Config, projection *managedchat.Projection, run container.Run, disk string) {
	t.Helper()
	var mounts []map[string]any
	for _, bind := range projection.Binds {
		mounts = append(mounts, map[string]any{"Source": bind.Source, "Destination": bind.Target, "RW": !bind.ReadOnly})
	}
	if projection.MemberMount == managedchat.MemberDataMount {
		for _, folder := range []struct {
			name, target string
			writable     bool
		}{{managedchat.MemberDataFolder, managedchat.MemberDataMount, false}, {managedchat.ClientDataFolder, managedchat.ClientDataMount, true}} {
			source, err := layout.BoxDataLeafRelative(cfg.Name, folder.name)
			if err != nil {
				t.Fatal(err)
			}
			mounts = append(mounts, map[string]any{"Source": filepath.Join(disk, source), "Destination": folder.target, "RW": folder.writable})
		}
	}
	labels := map[string]string{agentbox.LabelAgentbox: cfg.Name, agentbox.LabelSpace: cfg.Space,
		managedchat.RoomLabel: projection.RoomID, managedchat.BoxLabel: cfg.ID, managedchat.MemberLabel: projection.MemberID,
		managedchat.RoleLabel: "member", managedchat.IncarnationLabel: managedchat.NewID()}
	data, err := json.Marshal([]any{map[string]any{"Id": run.ID, "Name": cfg.Name,
		"State":  map[string]any{"Status": "running", "Running": true, "Pid": run.PID, "StartedAt": run.StartedAt},
		"Config": map[string]any{"Labels": labels}, "Mounts": mounts}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}
