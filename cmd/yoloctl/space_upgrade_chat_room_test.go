package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

func upgradeRoomSnapshot(boot *spaceconfig.Bootstrap, backend managedchat.ServerBackend, uploads bool, distribution string) chatUpgradeInventory {
	return chatUpgradeInventory{
		Room: &retainedChatRoom{ID: managedchat.NewID(), Disk: boot.DiskID, Generation: 7, Backend: backend,
			Prepared: true, Enabled: true, Schema: managedchat.LiveAccessRoomSchema, Distribution: distribution,
			Move: backend == "", UploadIDs: uploads},
		Plan: chatDataUpgradePlan{Disk: boot.DiskID},
	}
}

const (
	keptDeclined   = "Space fixture stays on its current build: its chat room switches only together with the VM. Run yoloctl space upgrade fixture when you want to switch."
	keptNoTerminal = "Space fixture stays on its current build: this upgrade needs your answer about the VM. Run yoloctl space upgrade fixture in a terminal."
	keptVMNeeded   = "Space fixture stays on its current build: this upgrade needs this build's VM. Run yoloctl space upgrade fixture in a terminal and answer yes to the VM recreation question."
	keptVMUnknown  = "Space fixture stays on its current build: could not verify the selected VM chat distribution. Resolve the VM comparison problem reported above, then run yoloctl space upgrade fixture again."
	keptStarted    = "The space was started to check its chat room and is running."
	roomReason     = "Space fixture needs a VM recreate to match this build: this space's chat room has no upload IDs, which this build's chat needs."
)

// A retained room reaches controller selection only after the actual pair
// and its VM selection were verified. A predecessor gets the existing question.
func TestSpaceUpgradeKeepsTheBuildOfARoomWithoutInviteSupport(t *testing.T) {
	const update = "controller update"
	readErr := errors.New("retained inventory unavailable")
	for _, tc := range []struct {
		name, image, answer string
		noTerminal          bool
		distribution        string
		uploads             bool
		statusErr           error
		want                string
		wantErr, asked      bool
		logArgs             []string
	}{
		{name: "declined old room with upload IDs", image: "changed", answer: "n\n", distribution: "predecessor", uploads: true, want: keptDeclined},
		{name: "declined without upload IDs", image: "changed", answer: "n\n", distribution: "predecessor", want: keptDeclined},
		{name: "no answer", image: "changed", distribution: "predecessor", want: keptDeclined, wantErr: true},
		{name: "no terminal", image: "changed", noTerminal: true, distribution: "predecessor", want: keptNoTerminal, wantErr: true},
		{name: "declined without a room", image: "changed", answer: "n\n", want: update},
		{name: "unreadable inventory", image: "changed", answer: "n\n", statusErr: readErr, want: "retained inventory unavailable", wantErr: true},
		{name: "comparison unknown and known predecessor", image: "unreadable", answer: "n\n", distribution: "predecessor", want: keptDeclined, asked: true},
		{name: "matching VM metadata cannot substitute for pair", image: "current", answer: "n\n", distribution: "predecessor", want: keptDeclined, asked: true},
		{name: "matching VM with a stopped verified pair", image: "current", distribution: "invites", uploads: true, want: update},
		{name: "declined VM with invite support and upload IDs", image: "changed", answer: "n\n", distribution: "invites", uploads: true, want: keptVMNeeded, wantErr: true},
		{name: "unanswered VM with invite support and upload IDs", image: "changed", distribution: "invites", uploads: true, want: keptVMNeeded, wantErr: true},
		{name: "no terminal with invite support and upload IDs", image: "changed", noTerminal: true, distribution: "invites", uploads: true, want: keptVMNeeded, wantErr: true},
		{name: "unverified media and pair", image: "unreadable", distribution: "invites", uploads: true, want: keptVMUnknown, wantErr: true},
		{name: "unverified media and pair quiet", image: "unreadable", distribution: "invites", uploads: true, want: keptVMUnknown, wantErr: true, logArgs: []string{"-q"}},
		{name: "unverified media and pair error level", image: "unreadable", distribution: "invites", uploads: true, want: keptVMUnknown, wantErr: true, logArgs: []string{"--log-level", "error"}},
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
			snapshot := chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: boot.DiskID}}
			if tc.distribution != "" {
				snapshot = upgradeRoomSnapshot(boot, managedchat.ServerBackendVM, tc.uploads, tc.distribution)
			}
			readRetainedChatInventory = func(_ context.Context, _ *retainedChatReader, b *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
				if participants || b.Bundle != boot.Bundle || b.Generation != boot.Generation {
					t.Fatalf("unexpected retained request through %s/%s", b.Bundle, b.Generation)
				}
				reads++
				return snapshot, tc.statusErr
			}
			probe := errors.New(update)
			newDeploymentVM = func() controllerDeploymentVM {
				return upgradeDeploymentProbe{require: func(string) error { return probe }}
			}
			var screen, logs bytes.Buffer
			root := newClientRootCmd()
			if err := root.PersistentFlags().Parse(tc.logArgs); err != nil {
				t.Fatal(err)
			}
			settings, err := logSettings(root.PersistentFlags(), func(string) string { return "" })
			if err != nil {
				t.Fatal(err)
			}
			// Set process verbosity as well as the captured logger's filter.
			t.Cleanup(logging.SetLogger(logging.Logger()))
			worker := logging.InitWorker(io.Discard, settings.Verbosity)
			t.Cleanup(func() { _ = worker.Close() })
			log := prettylog.New(&logs, prettylog.Options{Format: prettylog.FormatPlain, Verbosity: settings.Verbosity})
			t.Cleanup(logging.SetLogger(log))
			t.Cleanup(func() { _ = log.Close() })
			root.SetArgs([]string{"space", "upgrade", boot.Name})
			root.SetIn(strings.NewReader(tc.answer))
			root.SetOut(io.Discard)
			root.SetErr(&screen)
			err = root.ExecuteContext(t.Context())
			wantReads := 1
			if tc.want == update {
				wantReads++
			}
			if reads != wantReads {
				t.Fatalf("retained room read %d times, want %d", reads, wantReads)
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
			if tc.wantErr && tc.statusErr == nil && errorText(err) != tc.want {
				t.Fatalf("error text = %q, want %q", errorText(err), tc.want)
			}
			if got := out + errorText(err); !strings.Contains(got, tc.want) || strings.Contains(got, keptStarted) {
				t.Fatalf("missing %q:\n%s", tc.want, got)
			}
			if tc.want == keptVMUnknown {
				const cause = "could not compare this space's VM image with this build's: invalid default image identity."
				shown := logs.String()
				if strings.Count(shown, cause) != 1 || strings.Index(shown, tc.want) < strings.Index(shown, cause)+len(cause) {
					t.Fatalf("expected comparison problem once before the remedy:\n%s", shown)
				}
			}
			if asked := strings.Contains(logs.String(), roomReason); asked != tc.asked {
				t.Fatalf("question for the room asked=%v:\n%s", asked, logs.String())
			}
			if tc.asked && !strings.Contains(logs.String(), chatUploadsVMSentence(boot.Name)) {
				t.Fatalf("VM question lacks the chat sentence:\n%s", logs.String())
			}
			after, loadErr := loadRequiredSpaceBootstrap(boot.Name)
			if loadErr != nil || after.Bundle != boot.Bundle || after.Generation != boot.Generation || after.VM.Image != boot.VM.Image {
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
	readRetainedChatInventory = func(_ context.Context, _ *retainedChatReader, selected *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		if participants || selected.Bundle != boot.Bundle || selected.Generation != boot.Generation {
			t.Fatalf("wrong retained room request: %+v", selected)
		}
		record("retained room")
		return upgradeRoomSnapshot(boot, managedchat.ServerBackendFirecracker, false, "predecessor"), nil
	}
	var screen, logs bytes.Buffer
	t.Cleanup(bindCLITestLogger(t, &logs))
	if err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("n\n"), &screen); err != nil {
		t.Fatal(err)
	}
	want := "require disk,set mounts,bind disk,set resources,boot,deploy,ping,retained room"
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
	room := upgradeRoomSnapshot(boot, managedchat.ServerBackendVM, false, "predecessor")
	readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, got *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		verifyUpgradeHostUnlocked(t, ctx, boot.Name)
		if got.DiskID != boot.DiskID || got.Bundle != boot.Bundle || got.Generation != boot.Generation {
			t.Fatalf("wrong retained request: %+v", got)
		}
		if participants {
			return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: got.DiskID}}, nil
		}
		return room, nil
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

func TestSpaceUpgradeRetainedRC5BoxReachesVMReplacement(t *testing.T) {
	boot := retainedUpgradeFixture(t, "firecracker", false)
	controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Name: boot.Name, Status: "Running"}, true, nil
	}
	room := &retainedChatRoom{
		ID: managedchat.NewID(), Disk: boot.DiskID, Generation: 3, Prepared: true, Enabled: true,
		Schema: 1, Distribution: "predecessor", Move: true, Writer: "absent",
	}
	plan := chatDataUpgradePlan{Disk: boot.DiskID, Room: room.ID, RoomGeneration: room.Generation}
	var reads []bool
	readRetainedChatInventory = func(_ context.Context, _ *retainedChatReader, selected *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		if !sameUpgradeVMSelection(selected, boot) {
			t.Fatalf("wrong retained selection: %+v", selected)
		}
		reads = append(reads, participants)
		return roundTripRetainedChatInventory(t, chatUpgradeInventory{Room: room, Plan: plan}, boot.DiskID)
	}
	replacement := errors.New("fixture reached VM replacement")
	recreateCompatibleSpace = func(cmd *cobra.Command, selected *spaceconfig.Bootstrap) error {
		if err := verifyChatDataBeforeVMRemoval(cmd.Context(), selected, io.Discard); err != nil {
			return err
		}
		return replacement
	}
	if err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("y\n"), io.Discard); !errors.Is(err, replacement) {
		t.Fatalf("legacy box-backed inventory stopped before VM replacement: %v", err)
	}
	if !slices.Equal(reads, []bool{false, true, false, true}) {
		t.Fatalf("expected room and participant previews before review and removal: %v", reads)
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
	readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, selected *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		if participants {
			t.Fatal("wanted the initial room read")
		}
		return chatUpgradeInventory{}, retainedChatReadError(ctx, selected, lost)
	}
	err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("n\n"), io.Discard)
	if !errors.Is(err, lost) || !strings.Contains(err.Error(), "yoloctl space stop fixture && yoloctl space upgrade fixture") {
		t.Fatalf("err %v", err)
	}
}
