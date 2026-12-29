package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// Use the actual host command path. The stand-in guest has a companion, but
// its only controller exchange is the drain handshake in the second test.
func recordGuestCalls(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_GUEST_CALLS", calls)
	t.Setenv("TEST_GUEST_BINARY", self)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$TEST_GUEST_CALLS"
case "$*" in
    "shell yolo-fixture -- sudo /opt/yoloctl/bin/yoloctl controller-internal store-state") echo ready ;;
    "shell yolo-fixture -- sudo /opt/yoloctl/bin/yoloctl controller-internal connect")
        exec "$TEST_GUEST_BINARY" -test.run='^TestMountRechecksGuestAfterDrain$' ;;
    "shell yolo-fixture -- sudo /opt/yoloctl/bin/yoloctl controller-internal validate-grants")
        cat > "$TEST_GUEST_CALLS.grants"
        exit 1 ;;
    *) exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return calls
}

func TestGuestToolBeforeControllerDeployment(t *testing.T) {
	s := newLostShares(t, "lima", "Running")
	calls := recordGuestCalls(t)
	var out bytes.Buffer
	if err := nativeInfrastructure(t.Context(), s.boot.Name, "store-state", nil, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(calls)
	if err != nil || string(got) != "shell yolo-fixture -- sudo /opt/yoloctl/bin/yoloctl controller-internal store-state\n" ||
		out.String() != "ready\n" || len(s.events) != 0 {
		t.Fatalf("guest calls %q, output %q, events %v, error %v", got, out.String(), s.events, err)
	}
}

func TestMountRechecksGuestAfterDrain(t *testing.T) {
	if os.Getenv("TEST_GUEST_BINARY") != "" {
		wire := controller.NewWire(os.Stdin, os.Stdout)
		hello, err := wire.Read()
		if err != nil || hello.Type != "hello" || hello.Hello == nil || hello.Hello.Space != "fixture" {
			t.Fatalf("unexpected hello: %v", err)
		}
		if err := wire.Write(hello); err != nil {
			t.Fatal(err)
		}
		req, err := wire.Read()
		if err != nil || req.Type != "request" || req.Request == nil || req.Request.Method != "control.drain" {
			t.Fatalf("expected drain: %v", err)
		}
		if err := wire.Write(controller.Frame{Type: "exit"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	s := newLostShares(t, "lima", "Running")
	s.boot.Mounts = s.boot.Mounts[:1]
	s.thisBuild()
	dir, err := layout.SpaceBundleDir(s.boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "space.yaml")
	before, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	added := filepath.Join(canonicalTempDir(t), "added")
	var proposal []byte
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		switch req.Method {
		case "space.settings":
			settings := spaceconfig.Config{Name: "fixture", DefaultAccount: "personal", DefaultWorkdir: s.boot.Mounts[0].Source, AccountDiskID: s.boot.DiskID}
			return json.NewEncoder(streams.Out).Encode(settings)
		case "space.validate-grants":
			s.record(req.Method)
			proposal = bytes.Clone(req.Payload)
			return nil
		default:
			t.Fatalf("unexpected view %s", req.Method)
			return nil
		}
	}
	calls := recordGuestCalls(t)
	err = s.run("", "mount", "add", "fixture", added, "--yes")
	if err == nil || !strings.Contains(err.Error(), "mount change rejected; run space start fixture to reopen the unchanged controller") {
		t.Fatalf("mount: %v, events %v, log %s", err, s.events, s.said())
	}
	got, err := os.ReadFile(calls)
	const prefix = "shell yolo-fixture -- sudo /opt/yoloctl/bin/yoloctl controller-internal "
	if err != nil || string(got) != prefix+"connect\n"+prefix+"validate-grants\n" {
		t.Fatalf("calls %q, error %v", got, err)
	}
	checked, err := os.ReadFile(calls + ".grants")
	if err != nil || len(proposal) == 0 || !bytes.Equal(checked, proposal) {
		t.Fatalf("checked %q, proposed %q, error %v", checked, proposal, err)
	}
	after, err := os.Stat(file)
	if err != nil || !os.SameFile(before, after) || s.status != "Running" || !slices.Equal(s.events, []string{"space.validate-grants"}) {
		t.Fatalf("saved or restarted: %v, %s, %v", err, s.status, s.events)
	}
	if _, err := os.Lstat(added); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created folder before revalidation: %v", err)
	}
}
