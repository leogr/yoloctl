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
	"strconv"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/aircrelease"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spacelock"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// limaChatGuest answers the guest's chat provisioning from a state file and
// has no running controller.
const limaChatGuest = `#!/bin/sh
echo "$*" >> "$LIMA_CALLS"
case "$*" in
*provision-state*) cat "$LIMA_CHAT" ;;
*systemctl*) echo inactive ;;
"list "*) ;;
*) exit 1 ;;
esac
`

// createdLimaVM is the deployment's VM after the upgrade removed the old one.
type createdLimaVM struct {
	retainedUpgradeVM
	created *bool
}

func (v createdLimaVM) CreateWithSpec(context.Context, string, vmhost.Spec) error {
	*v.created = true
	return nil
}

// updateController is the deployment of "space start --update-controller".
func updateController(t *testing.T, boot *spaceconfig.Bootstrap) error {
	t.Helper()
	release, err := spacelock.TryAcquire(t.Context(), boot.Name, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	return startControllerSpaceImpl(t.Context(), boot, true, nil, io.Discard)
}

// The upgrade's new VM gets this build's program, then the chat install stops
// at its archive. The next upgrade must finish both, chat first: its check of
// the room needs the chat programs.
func TestSpaceUpgradeFinishesAfterACutChatInstall(t *testing.T) {
	boot := retainedUpgradeFixture(t, "lima", false)
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(t.TempDir(), "chat-state")
	t.Setenv("LIMA_CHAT", state)
	setChat := func(value string) {
		t.Helper()
		if err := os.WriteFile(state, []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	calls := simulatedLima(t, limaChatGuest)
	// A folder in the archive's place ends the install without a download.
	cache, err := layout.CacheRoot()
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(cache, "lima-chat", aircrelease.Pinned().Assets["arm64"].SHA256+".tar.gz")
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}

	var installed string // the build whose program is in the VM
	created := false
	var events []string
	installControllerBinary = func(context.Context, string) error { installed = identity; return nil }
	deployControllerInfrastructure = func(ctx context.Context, _, action string, input any, _, errw io.Writer) error {
		raw, err := os.ReadFile(calls)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(calls, 0); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "provision-state") {
			events = append(events, "chat")
		}
		events = append(events, action)
		if input.(controllerDeployment).Context.Bundle == installed {
			return nil
		}
		// deployController refuses before its first effect, in the VM.
		cmd := exec.CommandContext(ctx, "sh", "-c", "echo 'Error: bootstrap and installed controller builds differ' >&2; exit "+strconv.Itoa(exitRuntime))
		cmd.Stderr = errw
		return cmd.Run()
	}
	pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error { return nil }
	vm := retainedUpgradeVM{t: t, boot: boot, record: func(string) {}, start: func() error { return nil }}
	newDeploymentVM = func() controllerDeploymentVM { return createdLimaVM{vm, &created} }
	lookupDeploymentVM = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: "Running"}, created, nil
	}
	// The person stopped the space, as the upgrade advises.
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: "Stopped"}, true, nil
	}
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		out := json.NewEncoder(streams.Out)
		switch req.Method {
		case "control.drain":
			return errors.New("no controller answers")
		case "chat.status":
			return out.Encode(managedchat.Status{})
		case "box.inventory":
			return out.Encode([]controllerBoxView{})
		case upgradeDeclarationsMethod:
			return out.Encode(declarationUpgradeResult{})
		case chatMigrateMethod:
			return out.Encode(false)
		}
		t.Fatalf("unexpected controller request: %s", req.Method)
		return nil
	}

	setChat("pending-arm64")
	if err := updateController(t, boot); err == nil || !strings.Contains(err.Error(), "invalid Lima chat cache entry") || installed != identity || len(events) != 0 {
		t.Fatalf("interrupted deployment: installed %q, events %q, %v", installed, events, err)
	}
	saved, err := spaceconfig.LoadBootstrap(boot.Name)
	if err != nil || saved.Bundle != identity {
		t.Fatalf("selected build after the interruption: %+v, %v", saved, err)
	}

	// The archive is still unusable: the upgrade says so, and deploys nothing.
	var screen strings.Builder
	err = runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader(""), &screen)
	if err == nil || !strings.Contains(err.Error(), "invalid Lima chat cache entry") || len(events) != 0 {
		t.Fatalf("upgrade without the archive: events %q, %v\n%s", events, err, &screen)
	}

	setChat("installed")
	screen.Reset()
	if err := os.Truncate(calls, 0); err != nil {
		t.Fatal(err)
	}
	if err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader(""), &screen); err != nil {
		t.Fatalf("upgrade: %v\n%s", err, &screen)
	}
	if want := []string{"chat", "deploy", "chat", "deploy"}; !slices.Equal(events, want) {
		t.Fatalf("events %q, want %q", events, want)
	}
}

// Before the chat is known to be pending, an old controller may still run: it
// answers only its own selection, so the space keeps it.
func TestLimaDeploymentKeepsTheSelectionUntilTheChatIsPending(t *testing.T) {
	boot := retainedUpgradeFixture(t, "lima", false)
	t.Setenv("LIMA_CHAT", filepath.Join(t.TempDir(), "missing"))
	simulatedLima(t, limaChatGuest)
	installControllerBinary = func(context.Context, string) error { return nil }
	created := false
	vm := retainedUpgradeVM{t: t, boot: boot, record: func(string) {}, start: func() error { return nil }}
	newDeploymentVM = func() controllerDeploymentVM { return createdLimaVM{vm, &created} }
	lookupDeploymentVM = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: "Running"}, created, nil
	}
	previous := *boot
	if err := updateController(t, boot); err == nil || !strings.Contains(err.Error(), "read Lima chat provisioning state") {
		t.Fatalf("deployment: %v", err)
	}
	saved, err := spaceconfig.LoadBootstrap(boot.Name)
	if err != nil || saved.Bundle != previous.Bundle || saved.Generation != previous.Generation {
		t.Fatalf("selected build: %+v, %v", saved, err)
	}
}

// Builds before the early save could leave the new program in a VM whose
// space still selects the old build. Each upgrade then deploys the old
// selection and fails, so it names the commands that get out of it.
func TestSpaceUpgradeNamesTheWayOutOfAnEarlierInterruption(t *testing.T) {
	boot := retainedUpgradeFixture(t, "lima", false)
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(t.TempDir(), "chat-state")
	t.Setenv("LIMA_CHAT", state)
	if err := os.WriteFile(state, []byte("installed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	simulatedLima(t, limaChatGuest)
	installed := identity
	oldVersion := readInstalledUpgradeVersion
	t.Cleanup(func() { readInstalledUpgradeVersion = oldVersion })
	readInstalledUpgradeVersion = func(context.Context, *spaceconfig.Bootstrap, io.Writer) ([]byte, error) {
		return json.Marshal(map[string]string{"bundle": installed})
	}
	installControllerBinary = func(context.Context, string) error { installed = identity; return nil }
	deployControllerInfrastructure = func(_ context.Context, _, _ string, input any, _, _ io.Writer) error {
		if input.(controllerDeployment).Context.Bundle != identity {
			return errors.New("exit status 2")
		}
		return nil
	}
	pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error { return nil }
	created, status := true, ""
	vm := retainedUpgradeVM{t: t, boot: boot, record: func(string) {}, start: func() error { status = "Running"; return nil }}
	newDeploymentVM = func() controllerDeploymentVM { return createdLimaVM{vm, &created} }
	lookupDeploymentVM = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: "Running"}, true, nil
	}
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: status}, true, nil
	}
	upgrade := func() error {
		status = "Stopped" // as the upgrade advises
		cmd := newClientRootCmd()
		cmd.SetContext(t.Context())
		_, _, err := prepareRetainedUpgradeVM(cmd, boot)
		return err
	}

	want := "An earlier upgrade of space " + boot.Name + " was interrupted, and its VM already has another yoloctl build. Run yoloctl space start " + boot.Name + " --update-controller, then yoloctl space upgrade " + boot.Name + " again."
	if err := upgrade(); err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
	// The same failure with the selected build in the VM has another cause.
	installed = boot.Bundle
	if err := upgrade(); err == nil || !strings.Contains(err.Error(), "bring the selected controller online to check chat data: exit status 2") {
		t.Fatalf("failure of the selected build: %v", err)
	}

	installed = identity
	if err := updateController(t, boot); err != nil {
		t.Fatalf("space start --update-controller: %v", err)
	}
	if boot, err = spaceconfig.LoadBootstrap(boot.Name); err != nil {
		t.Fatal(err)
	}
	if err := upgrade(); err != nil {
		t.Fatalf("upgrade after the first command: %v", err)
	}
}
