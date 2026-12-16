package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
)

func upgradeRoomStatus(backend managedchat.ServerBackend, uploadIDs string, pending ...string) *managedchat.Status {
	return &managedchat.Status{
		Room:      &managedchat.Room{Prepared: true, RuntimeEnabled: true, Backend: backend},
		UploadIDs: uploadIDs,
		Pending:   pending,
	}
}

const (
	keptDeclined   = "Space fixture stays on its current build: its chat room switches only together with the VM. Run yoloctl space upgrade fixture when you want to switch."
	keptNoTerminal = "Space fixture stays on its current build: this upgrade needs your answer about the VM. Run yoloctl space upgrade fixture in a terminal."
	keptStarted    = "The space was started to check its chat room and is running."
	roomReason     = "Space fixture needs a VM recreate to match this build: this space's chat room has no upload IDs, which this build's chat needs."
)

// Decision A on a running space: the controller update runs only with no
// room, a room whose verified server has upload IDs, or an unobserved VM
// service whose VM the comparison found to be this build's. Every other end
// leaves the space's bundle and generation as they were and deploys nothing.
func TestSpaceUpgradeKeepsTheBuildOfARoomWithoutUploadIDs(t *testing.T) {
	const update = "controller update"
	readErr := errors.New("controller unreachable")
	for _, tc := range []struct {
		name        string
		image       string // "changed", "current" or "unreadable"
		noTerminal  bool
		answer      string
		status      *managedchat.Status
		statusErr   error
		want        string // update, a kept sentence, or an error substring
		wantErr     bool
		askedOnRoom bool
	}{
		{name: "declined with a room without upload IDs", image: "changed", answer: "n\n", status: upgradeRoomStatus(managedchat.ServerBackendVM, managedchat.UploadIDsNo), want: keptDeclined},
		{name: "older controller sends no field", image: "changed", answer: "n\n", status: upgradeRoomStatus(managedchat.ServerBackendVM, ""), want: keptDeclined},
		{name: "no answer", image: "changed", answer: "", status: upgradeRoomStatus(managedchat.ServerBackendVM, managedchat.UploadIDsNo), want: keptDeclined, wantErr: true},
		{name: "no terminal", image: "changed", noTerminal: true, status: upgradeRoomStatus(managedchat.ServerBackendVM, managedchat.UploadIDsNo), want: keptNoTerminal, wantErr: true},
		{name: "declined without a room", image: "changed", answer: "n\n", status: &managedchat.Status{}, want: update},
		{name: "declined with upload IDs", image: "changed", answer: "n\n", status: upgradeRoomStatus(managedchat.ServerBackendVM, managedchat.UploadIDsYes), want: update},
		{name: "unreadable status", image: "changed", answer: "n\n", statusErr: readErr, want: "read chat data before upgrade: controller unreachable", wantErr: true},
		{name: "failed comparison asks for the room", image: "unreadable", answer: "n\n", status: upgradeRoomStatus(managedchat.ServerBackendVM, managedchat.UploadIDsNo), want: keptDeclined, askedOnRoom: true},
		{name: "matching VM asks for the room", image: "current", answer: "n\n", status: upgradeRoomStatus(managedchat.ServerBackendVM, managedchat.UploadIDsNo), want: keptDeclined, askedOnRoom: true},
		{name: "matching VM with a stopped service", image: "current", status: upgradeRoomStatus(managedchat.ServerBackendVM, managedchat.UploadIDsUnknown, "managed chat service is stopped"), want: update},
		{name: "matching VM with unavailable inventory", image: "current", status: upgradeRoomStatus(managedchat.ServerBackendFirecracker, managedchat.UploadIDsUnknown, "runtime inventory unavailable: busy"), want: update},
		{name: "failed comparison with unavailable inventory", image: "unreadable", status: upgradeRoomStatus(managedchat.ServerBackendVM, managedchat.UploadIDsUnknown, "runtime inventory unavailable: busy"),
			want: "Space fixture stays on its current build: its chat server could not be checked (runtime inventory unavailable: busy). Run yoloctl chat ensure --space fixture, then yoloctl space upgrade fixture again.", wantErr: true},
		{name: "legacy box server not observed", image: "current", status: upgradeRoomStatus("", managedchat.UploadIDsUnknown),
			want: "Space fixture stays on its current build: its chat server could not be checked (the controller reported no cause). Run yoloctl chat ensure --space fixture, then yoloctl space upgrade fixture again.", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boot := retainedUpgradeFixture(t, "firecracker", false)
			switch tc.image {
			case "current":
				stubDefaultImage(t, boot.VM.Image, nil)
			case "unreadable":
				stubDefaultImage(t, "", errors.New("invalid default image identity"))
			}
			spaceUpgradeVMInteractive = func(*cobra.Command) bool { return !tc.noTerminal }
			controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
				return vmhost.Instance{Status: "Running"}, true, nil
			}
			reads := 0
			callControllerView = func(_ context.Context, b *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				if req.Method != "chat.status" || b.Bundle != boot.Bundle || b.Generation != boot.Generation {
					t.Fatalf("unexpected request %s through %s/%s", req.Method, b.Bundle, b.Generation)
				}
				reads++
				if tc.statusErr != nil {
					return tc.statusErr
				}
				return json.NewEncoder(streams.Out).Encode(tc.status)
			}
			probe := errors.New(update)
			newDeploymentVM = func() controllerDeploymentVM {
				return upgradeDeploymentProbe{require: func(string) error { return probe }}
			}
			var screen, logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader(tc.answer), &screen)
			if reads != 1 {
				t.Fatalf("chat status read %d times", reads)
			}
			out := screen.String() + logs.String()
			if tc.want == update {
				if !errors.Is(err, probe) {
					t.Fatalf("the controller update did not run: %v\n%s", err, out)
				}
				return
			}
			if errors.Is(err, probe) {
				t.Fatalf("the controller update ran\n%s", out)
			}
			if (err != nil) != tc.wantErr || tc.wantErr && !IsUserError(err) && tc.statusErr == nil {
				t.Fatalf("err %v, want error %v\n%s", err, tc.wantErr, out)
			}
			if got := out + errorText(err); !strings.Contains(got, tc.want) || strings.Contains(got, keptStarted) {
				t.Fatalf("missing %q:\n%s", tc.want, got)
			}
			if asked := strings.Contains(logs.String(), roomReason); asked != tc.askedOnRoom {
				t.Fatalf("question for the room asked=%v:\n%s", asked, logs.String())
			}
			if tc.askedOnRoom && !strings.Contains(logs.String(), chatUploadsVMSentence(boot.Name)) {
				t.Fatalf("VM question lacks the chat sentence:\n%s", logs.String())
			}
			after, loadErr := loadRequiredSpaceBootstrap(boot.Name)
			if loadErr != nil || after.Bundle != boot.Bundle || after.Generation != boot.Generation {
				t.Fatalf("selection changed: %+v %v", after, loadErr)
			}
		})
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// A declined stopped space starts with its own controller only, to read the
// room, and is left running on its current build.
func TestSpaceUpgradeDeclinedStoppedSpaceDeploysOnlyItsOwnController(t *testing.T) {
	boot := retainedUpgradeFixture(t, "firecracker", false)
	status := "Stopped"
	lookup := func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: status}, true, nil
	}
	controllerSpaceLookup, lookupDeploymentVM = lookup, lookup
	var events []string
	record := func(s string) { events = append(events, s) }
	newDeploymentVM = func() controllerDeploymentVM {
		return retainedUpgradeVM{t: t, boot: boot, record: record, start: func() error {
			status = "Running"
			return nil
		}}
	}
	deployControllerInfrastructure = func(_ context.Context, _, _ string, input any, _, _ io.Writer) error {
		d := input.(controllerDeployment)
		if d.Context.Bundle != boot.Bundle || d.Context.Generation != boot.Generation {
			t.Fatalf("deployed another controller: %+v", d.Context)
		}
		record("deploy")
		return nil
	}
	pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error {
		record("ping")
		return nil
	}
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		record(req.Method)
		return json.NewEncoder(streams.Out).Encode(upgradeRoomStatus(managedchat.ServerBackendFirecracker, managedchat.UploadIDsNo))
	}
	var screen, logs bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &logs))
	if err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("n\n"), &screen); err != nil {
		t.Fatal(err)
	}
	want := "require disk,set mounts,bind disk,set resources,boot,deploy,ping,chat.status"
	if strings.Join(events, ",") != want || !strings.Contains(logs.String(), keptDeclined+" "+keptStarted) ||
		!strings.Contains(logs.String(), "Starting space fixture to check its chat room.") || strings.Contains(logs.String(), "before VM replacement") {
		t.Fatalf("events %v\n%s", events, logs.String())
	}
	after, err := loadRequiredSpaceBootstrap(boot.Name)
	if err != nil || after.Bundle != boot.Bundle || after.Generation != boot.Generation {
		t.Fatalf("selection changed: %+v %v", after, err)
	}
}

// A yes to the question asked for the room runs the ordinary recreate with
// the chat data consent.
func TestSpaceUpgradeRoomQuestionYesRecreates(t *testing.T) {
	boot := retainedUpgradeFixture(t, "firecracker", false)
	stubDefaultImage(t, boot.VM.Image, nil)
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: "Running"}, true, nil
	}
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		if req.Method != "chat.status" {
			t.Fatalf("unexpected request %s", req.Method)
		}
		status := upgradeRoomStatus(managedchat.ServerBackendVM, managedchat.UploadIDsNo)
		status.Room.DiskID = boot.DiskID
		return json.NewEncoder(streams.Out).Encode(status)
	}
	readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, got *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		verifyUpgradeHostUnlocked(t, ctx, boot.Name)
		if !participants || got.DiskID != boot.DiskID || got.Bundle != boot.Bundle || got.Generation != boot.Generation {
			t.Fatalf("wrong retained participant request: %+v", got)
		}
		return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: got.DiskID}}, nil
	}
	replaced := errors.New("replaced")
	recreateCompatibleSpace = func(_ *cobra.Command, got *spaceconfig.Bootstrap) error {
		if got.Name != boot.Name {
			t.Fatalf("recreated %s", got.Name)
		}
		return replaced
	}
	var screen, logs bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &logs))
	if err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("y\n"), &screen); !errors.Is(err, replaced) {
		t.Fatalf("err %v\n%s", err, logs.String())
	}
	if !strings.Contains(logs.String(), roomReason) || !strings.Contains(logs.String(), "yoloctl space recreate fixture --update-vm-image") {
		t.Fatalf("question:\n%s", logs.String())
	}
}

// A space without a VM has no old chat to keep: the room check reads
// nothing and the upgrade goes on to create the VM as before.
func TestSpaceUpgradeWithoutAVMSkipsTheRoomCheck(t *testing.T) {
	boot := retainedUpgradeFixture(t, "firecracker", false)
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{}, false, nil
	}
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, _ controller.ClientIO) error {
		t.Fatalf("read %s without a VM", req.Method)
		return nil
	}
	probe := errors.New("controller update")
	newDeploymentVM = func() controllerDeploymentVM {
		return upgradeDeploymentProbe{require: func(string) error { return probe }}
	}
	if err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("n\n"), io.Discard); !errors.Is(err, probe) {
		t.Fatalf("the controller update did not run: %v", err)
	}
}

// The room check's first read of a running space carries the interrupted
// start advice, as on the accepted path.
func TestSpaceUpgradeRoomCheckKeepsTheInterruptedStartAdvice(t *testing.T) {
	boot := retainedUpgradeFixture(t, "firecracker", false)
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: "Running"}, true, nil
	}
	lost := &controller.BeforeRequestError{Cause: fmt.Errorf("controller handshake: %w", io.EOF)}
	callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, _ controller.ClientIO) error {
		if req.Method != "chat.status" {
			t.Fatal(req.Method)
		}
		return lost
	}
	err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("n\n"), io.Discard)
	if !errors.Is(err, lost) || !strings.Contains(err.Error(), "yoloctl space stop fixture && yoloctl space upgrade fixture") {
		t.Fatalf("err %v", err)
	}
}
