package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/operator"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/spf13/cobra"
)

// AIRC grants operator mode when a client joins, so a started operator box's
// role must be in the room before the start connects the box's client.
func TestStartedOperatorBoxGetsItsChatRoleBeforeTheConnect(t *testing.T) {
	const child = "YOLOCTL_TEST_START_ROLE_NATIVE"
	if os.Getenv(child) == "" { // the native environment is set once per process
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestStartedOperatorBoxGetsItsChatRoleBeforeTheConnect$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	store, _ := roomRuntimeFixture(t)
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: store.DiskID, DiskUUID: "fixture", DiskMount: store.Disk,
		ConfigDir: filepath.Join(store.Disk, "config"), CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(store.Disk, "host"),
		UID: store.UID, GID: store.GID, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(store.Disk, "catalogs"))
	operatorBox := []string{operator.Capability}
	for _, tc := range []struct {
		name         string
		capabilities []string
		failure      error
		want         []string
	}{
		{"operator", operatorBox, nil, []string{"roles", "connect"}},
		{"operator, roles fail", operatorBox, errors.New("role reload uncertain"), []string{"roles", "connect"}},
		{"ordinary box", nil, nil, []string{"connect"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events []string
			oldRoles, oldConnect := syncNativeChatRolesFn, connectStartedChatClient
			t.Cleanup(func() { syncNativeChatRolesFn, connectStartedChatClient = oldRoles, oldConnect })
			syncNativeChatRolesFn = func(ctx context.Context, space string) error {
				if _, limited := ctx.Deadline(); limited || space != "work" {
					t.Errorf("role publication uses the connect's time or another space: %v, %s", limited, space)
				}
				events = append(events, "roles")
				return tc.failure
			}
			connectStartedChatClient = func(context.Context, *agentbox.Config, io.Writer) error {
				events = append(events, "connect")
				return nil
			}
			notices := captureNotices(t)
			connectStartedChatParticipantFn(t.Context(), &agentbox.Config{Name: "lead", Space: "work", Capabilities: tc.capabilities}, io.Discard)
			if !slices.Equal(events, tc.want) {
				t.Fatalf("start did %v, want %v", events, tc.want)
			}
			if tc.failure != nil && !strings.Contains(notices.String(), tc.failure.Error()) || tc.failure == nil && notices.Len() != 0 {
				t.Fatalf("notices: %q", notices.String())
			}
			// The end of an operation reports the failure; the start does not.
			notices.Reset()
			connectStartedChatParticipantFn((&chatRoleOutcome{}).in(t.Context()), &agentbox.Config{Name: "lead", Space: "work", Capabilities: tc.capabilities}, io.Discard)
			if notices.Len() != 0 {
				t.Fatalf("notices within an operation: %q", notices.String())
			}
		})
	}
}

// A start saves an operator box's role, and then the disk's sync or applying
// the role to the room fails. The synchronization at the end finds nothing to
// change: it returns that failure and does not apply the role again, so
// nothing reports success.
func TestStartedOperatorRoleFailureFailsTheOperation(t *testing.T) {
	for _, tc := range []struct {
		name             string
		stream, unsynced bool
		want             string
	}{
		{"box start", false, false, "channel roles saved; runtime application pending"},
		{"before a stream", true, false, "channel roles saved; runtime application pending"},
		{"box start, disk", false, true, "file replaced; durability uncertain"},
		{"before a stream, disk", true, true, "file replaced; durability uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, inventory := roomRuntimeFixture(t)
			room, err := ensureManagedRoom(store, chatRuntimeRequest{backend: managedchat.ServerBackendVM, DefaultHuman: "person"}, inventory)
			if err != nil {
				t.Fatal(err)
			}
			cfg := &agentbox.Config{Name: "lead", ID: agentbox.NewIdentity(), Space: "work", Capabilities: []string{operator.Capability}}
			inventory.Declarations[cfg.Name] = cfg.ID
			if room, err = store.Enroll(managedchat.Box{Name: cfg.Name, ID: cfg.ID}, room.Generation, inventory); err != nil {
				t.Fatal(err)
			}
			// The saved role is out of date, so the first synchronization has
			// a change. This process is no native controller: the reload fails.
			if room, err = store.SetOperators(map[string]bool{room.Members[0].ID: true}, room.Generation, inventory); err != nil {
				t.Fatal(err)
			}
			boxes := []boxstate.Box{{Name: cfg.Name, Config: cfg, Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeMissing}}
			var results []error
			streamed := false
			events, status, err := runCompletionWrapper(t, func(cmd *cobra.Command) error {
				syncNativeChatRolesFn = func(ctx context.Context, space string) error {
					store := store
					if tc.unsynced && len(results) == 0 {
						store.Record = func(raw []byte) error { // the file is replaced, then its folder's sync fails
							if err := safepath.WriteFile(store.Disk, layout.ChatManifest, raw, 0o600); err != nil {
								return err
							}
							return &atomicfile.CommitError{Err: errors.New("injected directory fsync failure")}
						}
					}
					results = append(results, synchronizeChatRoles(ctx, space, store, boxes, io.Discard))
					return results[len(results)-1]
				}
				publishStartedChatRole(cmd.Context(), cfg)
				if tc.stream {
					if err := releaseSpaceOperation(cmd.Context()); err != nil {
						return err
					}
					streamed = true
				}
				return nil
			}, nil, false)
			if len(results) != 2 || results[0] == nil || results[1] != results[0] || !errors.Is(err, results[0]) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("synchronizations %v, command: %v", results, err)
			}
			if streamed || !slices.Equal(events, []string{"write"}) || len(status) != 0 {
				t.Fatalf("a failed role publication was reported as success: streamed %v, %v, %v", streamed, events, status)
			}
			if saved, err := store.Load(); err != nil || saved.Generation != room.Generation+1 || saved.Members[0].ChannelOperator {
				t.Fatalf("the role change was not saved once: %+v, %v", saved, err)
			}
		})
	}
}
