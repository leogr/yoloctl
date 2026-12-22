package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spacelock"
)

// A stop that stopped its box succeeds and records its completion, whatever
// happens to the chat roles afterwards. The warning says how to update them.
// A stop that failed keeps both errors.
func TestBoxStopSucceedsWithoutChatRoles(t *testing.T) {
	good := boxstate.Box{Name: "coder", Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeMissing, Config: &agentbox.Config{Name: "coder"}}
	bad := func(code boxstate.ReasonCode, cause string) error {
		_, err := chatInventory([]boxstate.Box{good, {Name: "writer", Declaration: boxstate.DeclarationInvalid, Runtime: boxstate.RuntimeStopped,
			ConfigError: cause, Reasons: []boxstate.Reason{{Code: code, Message: cause}}}})
		return fmt.Errorf("synchronize: %w", err)
	}
	const firstID, secondID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	other, failed := errors.New("reload reply lost"), errors.New("stop failed: box coder is still running")
	for _, tc := range []struct {
		name, want    string
		sync, stopErr error
		stored        string // writer's declaration
	}{
		{"old settings", "Chat roles were not updated. One or more boxes use schema_version 1. Run yoloctl space upgrade work on the host before starting or restarting boxes.",
			bad(boxstate.ReasonSchemaOne, "old"), nil, "schema_version: 1\nname: writer\nspace: work\n"},
		{"invalid declaration", "Chat roles were not updated because box writer has an invalid declaration: unknown field bogus. Run yoloctl box edit writer --space work on the host to correct it.",
			bad(boxstate.ReasonDeclarationInvalid, "unknown field bogus"), nil, "schema_version: 2\nname: writer\nspace: work\nid: " + firstID + "\nbogus: true\n"},
		// box edit refuses such a box, so nobody is sent there.
		{"two identities", "Chat roles were not updated. Box writer has conflicting declaration identities in PATH. Restore its original declaration and matching data from a known-good backup of this space before running yoloctl space upgrade work.",
			bad(boxstate.ReasonDeclarationInvalid, "duplicate id"), nil, "schema_version: 2\nname: writer\nspace: work\nid: " + firstID + "\nid: " + secondID + "\n"},
		{"other failure", "Chat roles were not updated: reload reply lost. Run yoloctl chat ensure --space work to update them.",
			other, nil, ""},
		{"failed stop", "", other, failed, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			t.Cleanup(bindCLITestLogger(t, &out))
			w, path := &besideWrapper{stopErr: tc.stopErr}, ""
			_, err := w.run(t, false, func(ctx context.Context, space string) (func(), error) {
				// run installed a passing synchronization.
				syncNativeChatRolesFn = func(context.Context, string) error {
					w.events = append(w.events, "role-sync")
					if tc.stored != "" {
						path, _ = layout.BoxPath(space, "writer")
						if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(tc.stored), 0o600)); err != nil {
							t.Fatal(err)
						}
					}
					return tc.sync
				}
				return spacelock.TryAcquire(ctx, space, true)
			}, &fakeBox{reads: []boxRead{{besideT, true}}})
			if tc.stopErr != nil {
				if !errors.Is(err, tc.stopErr) || !errors.Is(err, tc.sync) || strings.Contains(out.String(), "Chat roles") {
					t.Fatalf("failed stop: %v, logged %q", err, out.String())
				}
				return
			}
			if err != nil || !slices.Equal(w.events, []string{"gate", "slice2-stop", "role-sync", "complete"}) {
				t.Fatalf("stop: %v events %v", err, w.events)
			}
			if got := strings.Join(strings.Fields(out.String()), " "); !strings.HasSuffix(got, strings.Replace(tc.want, "PATH", path, 1)) {
				t.Fatalf("warning %q, want %q", got, tc.want)
			}
		})
	}
}

// A picture upload holds the chat, so the roles cannot be written beside it.
// The box is stopped all the same: the stop succeeds and says so.
func TestBoxStopSucceedsBesideAChatUpload(t *testing.T) {
	var out strings.Builder
	t.Cleanup(bindCLITestLogger(t, &out))
	runtimeAccountFixture(t) // its scope sources: no ports, no chat boxes
	newBoxStateResolver = runtimeAccountResolver(t, nil, nil)
	uploading, release := make(chan struct{}), make(chan struct{})
	w, wrote := &besideWrapper{}, false
	s := &controller.Server{Hello: controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "test", Space: "work", Generation: "test"},
		DiskID: "0123456789abcdef0123456789abcdef", Receipts: controller.Receipts{Dir: t.TempDir()}, Operations: controllerOperations}
	s.Execute = func(ctx context.Context, _ controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
		if req.Method == "chat.artifact.upload" {
			if err := streams.BeginEffects(ctx, chatIntent("")); err != nil {
				return 2, err
			}
			close(uploading)
			<-release
			return 0, nil
		}
		w.streams = &streams
		_, err := w.run(t, false, func(ctx context.Context, space string) (func(), error) {
			saveSpaceForTest(t, "work", "/work")
			syncNativeChatRolesFn = func(ctx context.Context, _ string) error {
				if err := controller.ExpandEffects(ctx, chatDomain); err != nil {
					return fmt.Errorf("chat role synchronization pending: %w", err)
				}
				wrote = true
				return nil
			}
			return spacelock.TryAcquire(ctx, space, true)
		}, &fakeBox{reads: []boxRead{{besideT, true}}})
		if err != nil {
			return 2, err
		}
		return 0, nil
	}
	call := func(id, method string) error {
		client, server := net.Pipe()
		done := make(chan struct{})
		go func() { defer close(done); s.ServeConn(t.Context(), server, controller.Principal{}) }()
		defer func() { <-done }()
		return controller.Call(t.Context(), client, s.Hello, controller.Request{ID: id, Method: method, Space: "work", Dash: -1}, controller.ClientIO{Out: io.Discard, Err: io.Discard})
	}
	uploaded := make(chan error, 1)
	go func() { uploaded <- call("upload-running-0123456789", "chat.artifact.upload") }()
	select {
	case <-uploading:
	case err := <-uploaded:
		t.Fatalf("the upload did not start: %v", err)
	}
	err := call("stop-beside-0123456789", "box.stop")
	close(release)
	if err != nil || wrote || !slices.Contains(w.events, "slice2-stop") {
		t.Fatalf("stop: %v, chat written %v, events %v, scopes %+v", err, wrote, w.events, w.intents)
	}
	want := "Chat roles were not updated: chat role synchronization pending: waiting for running operations in space work: upload-running-0123456789 (chat.artifact.upload). Run yoloctl chat ensure --space work to update them."
	if got := strings.Join(strings.Fields(out.String()), " "); !strings.Contains(got, want) {
		t.Fatalf("warning %q", got)
	}
	if err := <-uploaded; err != nil {
		t.Fatalf("upload: %v", err)
	}
}
