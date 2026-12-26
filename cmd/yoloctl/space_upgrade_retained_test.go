package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spacelock"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

type retainedUpgradeVM struct {
	controllerDeploymentVM // all other effects are unexpected
	t                      *testing.T
	boot                   *spaceconfig.Bootstrap
	record                 func(string)
	start                  func() error
}

func (v retainedUpgradeVM) RequireAccountDisk(_ context.Context, space, disk string) error {
	if space != v.boot.Name || disk != v.boot.DiskID {
		v.t.Fatalf("used a different account disk: %s %s", space, disk)
	}
	v.record("require disk")
	return nil
}

func (v retainedUpgradeVM) SetInstanceMounts(space string, mounts []vmhost.Mount) error {
	if space != v.boot.Name || len(mounts) == 0 {
		v.t.Fatalf("mounts were not configured for %s", space)
	}
	v.record("set mounts")
	return nil
}

func (v retainedUpgradeVM) SetAccountDisk(space, disk string, format bool) error {
	if space != v.boot.Name || disk != v.boot.DiskID || format {
		v.t.Fatalf("invalid retained disk binding: %s %s format=%v", space, disk, format)
	}
	v.record("bind disk")
	return nil
}

func (v retainedUpgradeVM) SetResources(_ context.Context, space string, r vmapi.Resources) error {
	if space != v.boot.Name || r.CPUs != v.boot.VM.CPUs || r.Memory != v.boot.VM.Memory {
		v.t.Fatalf("did not use saved resources: %+v", r)
	}
	v.record("set resources")
	return nil
}

func (v retainedUpgradeVM) Start(ctx context.Context, space string) error {
	if release, err := spacelock.TryAcquire(ctx, space, true); !errors.Is(err, spacelock.ErrBusy) {
		if release != nil {
			release()
		}
		v.t.Fatalf("retained boot ran outside the lifecycle lock: %v", err)
	}
	v.record("boot")
	return v.start()
}

func retainedUpgradeFixture(t *testing.T, backend string, missingChatPin bool) *spaceconfig.Bootstrap {
	t.Helper()
	shortYoloctlHome(t)
	boot := imageUpdateFixture(t)
	if backend == "lima" {
		boot.VM.Backend, boot.VM.Image = "lima", ""
		if err := boot.Save(); err != nil {
			t.Fatal(err)
		}
		template := string(vmhost.TemplateWithAccountDisk(nil, "", false))
		instance := template
		if missingChatPin {
			instance = strings.ReplaceAll(template, "# yoloctl-chat-profile: ", "# old-chat-profile: ")
		}
		limaStackFixture(t, boot.Name, template, instance)
		if missingChatPin && !errors.Is(lima.CheckChatVMProfile(boot.Name), lima.ErrChatVMProfileDiffers) {
			t.Fatal("fixture did not remove the chat pin")
		}
	} else {
		stubDefaultImage(t, filepath.Join(t.TempDir(), "changed"), nil)
	}
	stubOperatorClient(t, nil)
	oldView, oldFactory, oldLookup, oldDeployLookup := callControllerView, newDeploymentVM, controllerSpaceLookup, lookupDeploymentVM
	oldCompat, oldRecreate := checkCommandVMCompatibility, recreateCompatibleSpace
	oldDeploy, oldPing, oldInstall := deployControllerInfrastructure, pingDeployedController, installControllerBinary
	oldInteractive, oldHost := spaceUpgradeVMInteractive, nestedHostFacts
	oldChatInventory, oldMounts := readRetainedChatInventory, configuredMounts
	configuredMounts = func(string) ([]vmhost.Mount, error) { return nil, nil }
	t.Cleanup(func() {
		configuredMounts = oldMounts
		callControllerView, newDeploymentVM, controllerSpaceLookup, lookupDeploymentVM = oldView, oldFactory, oldLookup, oldDeployLookup
		checkCommandVMCompatibility, recreateCompatibleSpace = oldCompat, oldRecreate
		deployControllerInfrastructure, pingDeployedController, installControllerBinary = oldDeploy, oldPing, oldInstall
		spaceUpgradeVMInteractive, nestedHostFacts = oldInteractive, oldHost
		readRetainedChatInventory = oldChatInventory
	})
	readRetainedChatInventory = func(_ context.Context, _ *retainedChatReader, selected *spaceconfig.Bootstrap, _ bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: selected.DiskID}}, nil
	}
	spaceUpgradeVMInteractive = func(*cobra.Command) bool { return true }
	nestedHostFacts = func() vmapi.NestedHostFacts { return vmapi.NestedHostFacts{OS: "linux"} }
	checkCommandVMCompatibility = func(context.Context, *spaceconfig.Bootstrap) error { return nil }
	recreateCompatibleSpace = func(*cobra.Command, *spaceconfig.Bootstrap) error {
		t.Fatal("unexpected VM replacement")
		return nil
	}
	installControllerBinary = func(context.Context, string) error {
		t.Fatal("installed the invoking companion before retirement consent")
		return nil
	}
	newDeploymentVM = func() controllerDeploymentVM {
		t.Fatal("unexpected boot or deployment")
		return nil
	}
	return boot
}

func runRetainedUpgrade(ctx context.Context, space string, input io.Reader, errw io.Writer) error {
	cmd := newClientRootCmd()
	cmd.SetArgs([]string{"space", "upgrade", space})
	cmd.SetIn(input)
	cmd.SetOut(io.Discard)
	cmd.SetErr(errw)
	return cmd.ExecuteContext(ctx)
}

func verifyUpgradeHostUnlocked(t *testing.T, ctx context.Context, space string) {
	t.Helper()
	release, err := spacelock.TryAcquire(ctx, space, true)
	if err != nil {
		t.Fatalf("read or replacement ran under the outer lifecycle lock: %v", err)
	}
	release()
}

func TestSpaceUpgradeBootsRetainedVMAndSelectedControllerBeforeReadingChat(t *testing.T) {
	for _, tc := range []struct {
		name, backend string
		sameBundle    bool
	}{
		{name: "Lima missing only its chat pin", backend: "lima"},
		{name: "Firecracker changed default image", backend: "firecracker"},
		{name: "same selected and invoking build", backend: "firecracker", sameBundle: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boot := retainedUpgradeFixture(t, tc.backend, true)
			current, err := controller.ExecutableIdentity()
			if err != nil {
				t.Fatal(err)
			}
			if tc.sameBundle {
				boot.Bundle = current
				if err := boot.Save(); err != nil {
					t.Fatal(err)
				}
			}
			var events []string
			record := func(s string) { events = append(events, s) }
			var screen, logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			status, replaced, ready := "Stopped", false, false
			lookup := func(context.Context, string) (vmhost.Instance, bool, error) {
				return vmhost.Instance{Status: status}, true, nil
			}
			controllerSpaceLookup, lookupDeploymentVM = lookup, lookup
			newDeploymentVM = func() controllerDeploymentVM {
				return retainedUpgradeVM{t: t, boot: boot, record: record, start: func() error {
					if !strings.Contains(screen.String(), "[y/N]") || status != "Stopped" {
						t.Fatal("booted before the question or more than once")
					}
					status = "Running"
					return nil
				}}
			}
			deployControllerInfrastructure = func(ctx context.Context, space, action string, input any, _, _ io.Writer) error {
				d := input.(controllerDeployment)
				if status != "Running" || space != boot.Name || action != "deploy" || d.Initialize != nil ||
					d.Context.Bundle != boot.Bundle || d.Context.Generation != boot.Generation || d.Context.DiskID != boot.DiskID {
					t.Fatalf("wrong retained deployment: %+v", d)
				}
				if release, err := spacelock.TryAcquire(ctx, space, true); !errors.Is(err, spacelock.ErrBusy) {
					if release != nil {
						release()
					}
					t.Fatalf("selected controller deployed outside lifecycle lock: %v", err)
				}
				record("deploy")
				return nil
			}
			pingDeployedController = func(_ context.Context, got *spaceconfig.Bootstrap, method string, _ io.Writer) error {
				if got.Bundle != boot.Bundle || got.Generation != boot.Generation || method != "control.ping" {
					t.Fatalf("wrong readiness probe: %s", method)
				}
				ready = true
				record("ping")
				return nil
			}
			readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, b *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
				if status != "Running" || !ready {
					t.Fatalf("read inventory before the selected controller was ready: %+v", b)
				}
				verifyUpgradeHostUnlocked(t, ctx, boot.Name)
				if replaced {
					if b.Bundle != current || b.Generation != "replacement" {
						t.Fatalf("did not use replacement controller: %+v", b)
					}
					record("replacement chat inventory")
				} else {
					if b.Bundle != boot.Bundle || b.Generation != boot.Generation {
						t.Fatalf("wrong retained controller: %+v", b)
					}
					if participants {
						record("retained chat inventory")
					} else {
						record("retained room")
					}
				}
				return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: b.DiskID}}, nil
			}
			callControllerView = func(ctx context.Context, b *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				if status != "Running" || !ready {
					t.Fatalf("shell request before the old controller was ready: %s", req.Method)
				}
				verifyUpgradeHostUnlocked(t, ctx, boot.Name)
				if !replaced && (req.Method != "chat.status" || b.Bundle != boot.Bundle || b.Generation != boot.Generation) {
					t.Fatalf("wrong selected controller on the old VM: %s %s %s", req.Method, b.Bundle, b.Generation)
				}
				if replaced && (b.Bundle != current || b.Generation != "replacement") {
					t.Fatalf("did not use replacement controller: %s %s", b.Bundle, b.Generation)
				}
				record(req.Method)
				out := json.NewEncoder(streams.Out)
				switch req.Method {
				case "chat.status":
					return out.Encode(managedchat.Status{})
				case "box.inventory":
					return out.Encode([]controllerBoxView{})
				case upgradeDeclarationsMethod:
					return out.Encode(declarationUpgradeResult{})
				case chatMigrateMethod:
					return out.Encode(false)
				default:
					t.Fatalf("unexpected controller request: %s", req.Method)
					return nil
				}
			}
			recreateCompatibleSpace = func(cmd *cobra.Command, b *spaceconfig.Bootstrap) error {
				verifyUpgradeHostUnlocked(t, cmd.Context(), boot.Name)
				record("replace")
				replaced = true
				b.Bundle, b.Generation = current, "replacement"
				return b.Save()
			}
			if err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("y\n"), &screen); err != nil {
				t.Fatal(err)
			}
			want := []string{"require disk", "set mounts", "bind disk", "set resources", "boot", "deploy", "ping", "retained room", "retained chat inventory", "replace", upgradeDeclarationsMethod, chatMigrateMethod, "replacement chat inventory", "box.inventory", "chat.status"}
			if !slices.Equal(events, want) ||
				!strings.Contains(logs.String(), "Starting space fixture to check chat data before VM replacement.") ||
				!strings.Contains(logs.String(), "Upgraded space fixture") ||
				strings.Contains(screen.String()+logs.String(), "limactl start") ||
				strings.Contains(screen.String()+logs.String(), "use the yoloctl build for selected controller") {
				t.Fatalf("events %v\nstderr %s\nlogs %s", events, &screen, &logs)
			}
		})
	}
}

func TestSpaceUpgradeChecksRetainedInventoryFailureBeforeRecoveryAdvice(t *testing.T) {
	lost := &controller.BeforeRequestError{Cause: fmt.Errorf("controller handshake: %w", io.EOF)}
	unknown := &controller.OutcomeUnknown{ID: "original-request", Method: chatMigrateMethod, Space: "fixture", Cause: io.EOF}
	older := &controller.ExitError{Status: 2, Message: fmt.Sprintf("controller protocol mismatch (client %d, controller %d)", controller.ProtocolVersion, controller.OlderProtocol)}
	for _, tc := range []struct {
		name, status string
		err          error
		want         string
	}{
		{name: "interrupted boot", status: "Running", err: lost, want: "yoloctl space stop fixture && yoloctl space upgrade fixture"},
		{name: "confirmed stop", status: "Stopped", err: lost, want: "Space fixture stopped during upgrade. Run yoloctl space upgrade fixture again."},
		{name: "different disk", status: "Stopped", err: lost},
		{name: "failed lookup", status: "Stopped", err: lost},
		{name: "lost reply", status: "Stopped", err: unknown, want: "yoloctl space operation fixture original-request"},
		{name: "protocol refusal", status: "Running", err: older, want: "Upgrade fixture with yoloctl v0.5.0 first"},
		{name: "ordinary error", status: "Running", err: errors.New("unrelated inventory error")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boot := retainedUpgradeFixture(t, "firecracker", false)
			reads, lookups := 0, 0
			controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
				lookups++
				if reads == 0 {
					return vmhost.Instance{Status: "Running"}, true, nil
				}
				switch tc.name {
				case "failed lookup":
					return vmhost.Instance{}, false, errors.New("lookup unavailable")
				case "different disk":
					changed := *boot
					changed.DiskID = strings.Repeat("2", 32)
					if err := changed.Save(); err != nil {
						t.Fatal(err)
					}
				}
				return vmhost.Instance{Status: tc.status}, true, nil
			}
			readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, b *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
				if participants || b.Bundle != boot.Bundle || b.Generation != boot.Generation {
					t.Fatalf("wrong retained request: %+v", b)
				}
				reads++
				return chatUpgradeInventory{}, retainedChatReadError(ctx, b, tc.err)
			}

			err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("y\n"), io.Discard)
			if !errors.Is(err, tc.err) || reads != 1 || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("reads=%d err=%v", reads, err)
			}
			for _, hint := range []string{"space stop fixture", "stopped during upgrade"} {
				if !strings.Contains(tc.want, hint) && strings.Contains(err.Error(), hint) {
					t.Fatalf("unexpected guidance: %v", err)
				}
			}
			if tc.err != lost && lookups != 1 {
				t.Fatalf("rechecked VM for unrelated or uncertain error: %d", lookups)
			}
		})
	}
}

func TestSpaceUpgradeDefersRetirementOnChatNoOrEOF(t *testing.T) {
	for _, repair := range []bool{false, true} {
		for _, answer := range []string{"n\n", "\x04"} {
			t.Run(fmt.Sprintf("repair=%t/EOF=%t", repair, answer == "\x04"), func(t *testing.T) {
				boot := retainedUpgradeFixture(t, "lima", !repair)
				status, ready, replaced, projected := "Stopped", false, false, false
				bootCount, deployCount, migrations := 0, 0, 0
				lookup := func(context.Context, string) (vmhost.Instance, bool, error) {
					return vmhost.Instance{Status: status}, true, nil
				}
				controllerSpaceLookup, lookupDeploymentVM = lookup, lookup
				if repair {
					checkCommandVMCompatibility = func(context.Context, *spaceconfig.Bootstrap) error {
						if replaced {
							return nil
						}
						return &spaceVMCompatibilityError{Space: boot.Name, Backend: "lima"}
					}
				}
				newDeploymentVM = func() controllerDeploymentVM {
					return retainedUpgradeVM{t: t, boot: boot, record: func(string) {}, start: func() error {
						bootCount++
						status = "Running"
						return nil
					}}
				}
				deployControllerInfrastructure = func(_ context.Context, _ string, action string, input any, _, _ io.Writer) error {
					d := input.(controllerDeployment)
					if action != "deploy" || d.Initialize != nil || d.Context.Bundle != boot.Bundle || d.Context.Generation != boot.Generation {
						t.Fatalf("changed selected controller: %+v", d)
					}
					deployCount++
					return nil
				}
				pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error {
					ready = true
					return nil
				}

				member := managedchat.Member{ID: managedchat.NewID(), Name: "worker", BoxID: managedchat.NewID()}
				room := &managedchat.Room{ID: managedchat.NewID(), DiskID: boot.DiskID, Generation: 7, Prepared: true, RuntimeEnabled: true, Members: []managedchat.Member{member}}
				legacy, err := layout.ChatMemberRelative(room.ID, member.ID)
				if err != nil {
					t.Fatal(err)
				}
				id := strings.Repeat("a", 64)
				run := container.Run{ID: id, StartedAt: "fixture"}
				readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, b *spaceconfig.Bootstrap, participants bool, approved chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
					if !ready || status != "Running" || b.DiskID != boot.DiskID {
						t.Fatalf("read inventory without the selected controller: %+v", b)
					}
					verifyUpgradeHostUnlocked(t, ctx, boot.Name)
					if !participants {
						return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: b.DiskID}}, nil
					}
					snapshot := chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: b.DiskID, Room: room.ID, RoomGeneration: room.Generation}}
					if projected {
						return snapshot, nil
					}
					target := chatDataUpgradeTarget{Box: member.Name, BoxID: member.BoxID, Member: member.ID, Run: run}
					if replaced {
						if len(approved.Targets) != 1 || approved.Targets[0] != target {
							t.Fatalf("replacement lost the approved retired target: %+v", approved)
						}
						target.Retired = true
					}
					snapshot.Plan.Targets = []chatDataUpgradeTarget{target}
					return snapshot, nil
				}
				callControllerView = func(ctx context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
					if !ready || status != "Running" {
						t.Fatal("read inventory without the selected controller")
					}
					verifyUpgradeHostUnlocked(t, ctx, boot.Name)
					out := json.NewEncoder(streams.Out)
					switch req.Method {
					case "chat.status":
						var members []managedchat.MemberStatus
						if replaced {
							plan := chatDataUpgradePlan{Disk: boot.DiskID, Room: room.ID}
							proof := plan.retirement(chatDataUpgradeTarget{BoxID: member.BoxID, Member: member.ID, Run: run})
							members = []managedchat.MemberStatus{{ID: member.ID, BoxDataProjection: projected, UpgradeRetirement: &proof}}
						}
						return out.Encode(managedchat.Status{Room: room, Members: members})
					case "box.inventory":
						row := controllerBoxView{
							State:  boxstate.Box{Name: member.Name, Runtime: boxstate.RuntimeStopped, Declaration: boxstate.DeclarationDeclared},
							Config: &agentbox.Config{ID: member.BoxID}, Container: &container.Container{ID: id[:12]},
						}
						if replaced {
							row.State.Runtime, row.Container = boxstate.RuntimeMissing, nil
						}
						return out.Encode([]controllerBoxView{row})
					case "box.inspect":
						return out.Encode(inspectReport{Runtime: &inspectRuntime{Labels: map[string]string{
							managedchat.RoomLabel: room.ID, managedchat.BoxLabel: member.BoxID, managedchat.MemberLabel: member.ID,
						}, Mounts: []inspectMount{{Source: filepath.Join(layout.AccountDiskMount(boot.DiskID), legacy), Destination: managedchat.IdentityMount, ReadOnly: true}}}})
					case boxDriftMethod:
						if replaced {
							return out.Encode([]boxDriftView{{Name: member.Name, Drift: boxstate.DriftNeedsCreate}})
						}
						return out.Encode([]boxDriftView{{Name: member.Name, Drift: boxstate.DriftInSync, Upgrade: &upgradeTarget{Run: run}}})
					case upgradeDeclarationsMethod:
						return out.Encode(declarationUpgradeResult{})
					case chatMigrateMethod:
						if !replaced {
							t.Fatal("post-replacement migration began before consent")
						}
						return out.Encode(false)
					default:
						t.Fatal(req.Method)
						return nil
					}
				}

				master, terminal, err := pty.Open()
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = master.Close() }()
				defer func() { _ = terminal.Close() }()
				read := readTerminalToMarker(master)
				if _, err := io.WriteString(master, "y\n"+answer); err != nil {
					t.Fatal(err)
				}
				// Exercise the interactive step outcome on repair, and plain
				// step output on the optional offer with the same real terminal.
				_, _, logs := restartPresentationFixture(t, repair, prettylog.Normal)
				if err := runRetainedUpgrade(t.Context(), boot.Name, terminal, terminal); err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(terminal, terminalDrainMarker); err != nil {
					t.Fatal(err)
				}
				screen := <-read
				_ = terminal.Close()
				if !strings.Contains(screen, "Move the chat data") || strings.Contains(logs.String()+screen, "Upgraded space") ||
					strings.Count(logs.String()+screen, "Upgrade deferred for fixture.") != 1 {
					t.Fatalf("wrong deferral\nterminal %s\nlogs %s", screen, logs)
				}
				persisted, err := spaceconfig.LoadBootstrap(boot.Name)
				if err != nil || persisted.Bundle != boot.Bundle || persisted.Generation != boot.Generation ||
					replaced || projected || status != "Running" || bootCount != 1 || deployCount != 1 {
					t.Fatalf("decline altered the retained deployment: %+v, %v", persisted, err)
				}

				// The next accepted invocation uses the VM the decline left
				// running and preserves the stopped participant's launch intent.
				if repair || answer != "n\n" {
					return // one successful continuation is enough
				}
				recreateCompatibleSpace = func(cmd *cobra.Command, b *spaceconfig.Bootstrap) error {
					verifyUpgradeHostUnlocked(t, cmd.Context(), boot.Name)
					approved := cmd.Context().Value(chatDataUpgradeApproval{}).(chatDataUpgradePlan)
					if len(approved.Targets) != 1 || approved.Targets[0].Running || approved.Targets[0].Run != run {
						t.Fatalf("lost the stopped participant's approved runtime: %+v", approved)
					}
					identity, err := controller.ExecutableIdentity()
					if err != nil {
						return err
					}
					replaced = true
					b.Bundle, b.Generation = identity, "replacement"
					return b.Save()
				}
				oldSend := sendChatDataUpgrade
				t.Cleanup(func() { sendChatDataUpgrade = oldSend })
				sendChatDataUpgrade = func(_ context.Context, _ *spaceconfig.Bootstrap, req chatDataUpgradeRequest, _, _ io.Writer) error {
					if !replaced || len(req.Targets) != 1 || req.Targets[0].Running || !req.Targets[0].Retired || req.Targets[0].Run != run {
						t.Fatalf("unexpected migration dispatch: %+v", req)
					}
					migrations++
					projected = true
					return nil
				}
				if err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("y\ny\n"), io.Discard); err != nil {
					t.Fatal(err)
				}
				if !replaced || migrations != 1 || !projected || bootCount != 1 || deployCount != 1 {
					t.Fatalf("replace=%t migrations=%d projected=%t boots=%d deploys=%d", replaced, migrations, projected, bootCount, deployCount)
				}
			})
		}
	}
}

// A fake limactl emits the same stopped-instance instruction as a real shell.
// Keeping its executable name exercises scope at the subprocess boundary.
func upgradeDiagnosticCommand(t *testing.T) func(context.Context, ...string) *exec.Cmd {
	t.Helper()
	p := filepath.Join(t.TempDir(), lima.DefaultBinary)
	body := "#!/bin/sh\n" +
		"printf '%s' \"$1\" >&2\n" +
		"printf '%s\\n' \"$2\" >&2\n" +
		"printf '%s\\n' \"$3\" >&2\n" +
		"printf '%s' \"$4\" >&2\n" +
		"exit 9\n"
	if err := os.WriteFile(p, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return func(ctx context.Context, args ...string) *exec.Cmd { return exec.CommandContext(ctx, p, args...) }
}

func TestSpaceUpgradeFiltersOnlyItsLimaStoppedFatal(t *testing.T) {
	const prefix = "time=\"2026-12-14T08:14:54+01:00\" level="
	message := " msg=\"instance `yolo-fixture` is stopped, run `limactl start yolo-fixture` to start the instance\""
	fatal, adjacent := prefix+"fatal"+message, prefix+"error"+message
	for _, debug := range []string{"", "1"} {
		t.Run("debug="+debug, func(t *testing.T) {
			t.Setenv("YOLOCTL_DEBUG", debug)
			newCommand := upgradeDiagnosticCommand(t)
			ctx := withSpaceUpgradeDiagnostics(t.Context(), "fixture")
			for _, phase := range []string{"deploy", chatMigrateMethod, "box.inventory"} {
				t.Run(phase, func(t *testing.T) {
					child := newCommand(ctx, fatal[:61], fatal[61:], adjacent, fatal)
					var screen bytes.Buffer
					var flush func()
					if phase == "deploy" {
						flush = lima.AttachDiagnosticStderr(ctx, child, &screen)
					} else {
						flush = attachControllerBridgeStderr(ctx, child, controller.Request{Method: phase}, controller.ClientIO{Err: &screen})
					}
					err := child.Run()
					flush()
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != 9 || screen.String() != adjacent+"\n" {
						t.Fatalf("status %v, output %q", err, screen.String())
					}
				})
			}
			cmd := newCommand(ctx)
			if s := lima.FilterCommandStderr(ctx, cmd, adjacent+"\n"+fatal); s != adjacent+"\n" {
				t.Fatalf("captured diagnostics were changed: %q", s)
			}
			other := withSpaceUpgradeDiagnostics(t.Context(), "other")
			if s := lima.FilterCommandStderr(other, cmd, fatal); s != fatal {
				t.Fatalf("filtered another instance: %q", s)
			}
			if s := lima.FilterCommandStderr(t.Context(), cmd, fatal); s != fatal {
				t.Fatalf("filtered outside upgrade: %q", s)
			}
		})
	}
}

func TestSpaceUpgradeDeploysSelectedControllerAfterCompatibilityBoot(t *testing.T) {
	boot := retainedUpgradeFixture(t, "lima", false)
	beforeInstance, beforeShell := spaceOpenShellInstance, spaceOpenShellInitCommand
	t.Cleanup(func() { spaceOpenShellInstance, spaceOpenShellInitCommand = beforeInstance, beforeShell })
	var events []string
	record := func(s string) { events = append(events, s) }
	status := "Stopped"
	lookup := func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: status}, true, nil
	}
	controllerSpaceLookup, lookupDeploymentVM, spaceOpenShellInstance = lookup, lookup, lookup
	spaceOpenShellInitCommand = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		if status != "Running" {
			t.Fatal("live probe before boot")
		}
		record("probe")
		return exec.CommandContext(ctx, "sh", "-c", "exit 78")
	}
	newDeploymentVM = func() controllerDeploymentVM {
		return retainedUpgradeVM{t: t, boot: boot, record: record, start: func() error {
			status = "Running"
			return nil
		}}
	}
	deployControllerInfrastructure = func(ctx context.Context, space, _ string, input any, _, _ io.Writer) error {
		d := input.(controllerDeployment)
		if d.Context.Bundle != boot.Bundle || d.Context.Generation != boot.Generation || d.Initialize != nil {
			t.Fatalf("wrong retained deployment: %+v", d)
		}
		if release, err := spacelock.TryAcquire(ctx, space, true); !errors.Is(err, spacelock.ErrBusy) {
			if release != nil {
				release()
			}
			t.Fatalf("selected controller deployed outside lifecycle lock: %v", err)
		}
		record("deploy")
		return nil
	}
	pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error {
		record("ping")
		return nil
	}
	afterInspection := errors.New("stop before replacement")
	recreateCompatibleSpace = func(cmd *cobra.Command, b *spaceconfig.Bootstrap) error {
		verifyUpgradeHostUnlocked(t, cmd.Context(), b.Name)
		record("replace")
		return afterInspection
	}
	callControllerView = func(ctx context.Context, b *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
		verifyUpgradeHostUnlocked(t, ctx, boot.Name)
		if b.Bundle != boot.Bundle || b.Generation != boot.Generation || req.Method != "chat.status" {
			t.Fatalf("checked wrong retained controller: %+v, %s", b, req.Method)
		}
		record(req.Method)
		return json.NewEncoder(streams.Out).Encode(managedchat.Status{})
	}
	readRetainedChatInventory = func(ctx context.Context, reader *retainedChatReader, b *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		if b.Bundle != boot.Bundle || b.Generation != boot.Generation {
			t.Fatalf("read outside the retained deployment: %+v", b)
		}
		if !participants && reader.reviewed != nil {
			if release, err := spacelock.TryAcquire(ctx, b.Name, true); err == nil {
				release()
				t.Fatal("the retained room recheck lacked the host lifecycle lock")
			}
			record("retained room recheck")
		} else {
			verifyUpgradeHostUnlocked(t, ctx, b.Name)
			if participants {
				record("retained chat inventory")
			} else {
				record("retained room")
			}
		}
		return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: b.DiskID}}, nil
	}

	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = terminal.Close() }()
	read := readTerminalToMarker(master)
	if _, err := io.WriteString(master, "y\n"); err != nil {
		t.Fatal(err)
	}
	if err := runRetainedUpgrade(t.Context(), boot.Name, terminal, terminal); !errors.Is(err, afterInspection) {
		t.Fatal(err)
	}
	if _, err := io.WriteString(terminal, terminalDrainMarker); err != nil {
		t.Fatal(err)
	}
	screen := <-read
	_ = terminal.Close()
	// The compatibility repair switches the room on yes: the warning comes first.
	if at, question := strings.Index(string(screen), chatUploadsVMSentence(boot.Name)), strings.Index(string(screen), "Recreate VM "+boot.Name+" now?"); at < 0 || question < at {
		t.Fatalf("no upload warning before the compatibility question: %q", screen)
	}
	// Lima proves nothing here, so the space's own controller reads the room
	// first (Decision A); the compatibility probe follows in the start.
	want := []string{"require disk", "set mounts", "bind disk", "set resources", "boot", "deploy", "ping", "retained room", "retained room recheck", "probe", "retained chat inventory", "replace"}
	if !slices.Equal(events, want) {
		t.Fatalf("startup and repair events: %v", events)
	}
}

func TestSpaceUpgradeDoesNotBootAnUnprovenRetainedVM(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		want         string
	}{
		{name: "missing", want: "no retained VM"},
		{name: "unknown", status: "Broken", want: "Broken"},
		{name: "paused", status: "Paused", want: "host storage is low"},
		{name: "unavailable", want: "cannot list instances"},
		{name: "changed disk", want: "changed during consent"},
		{name: "pending image", want: "pending VM image update"},
		{name: "import", want: "resume setup before upgrading"},
		{name: "cancelled", want: "context canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boot := retainedUpgradeFixture(t, "firecracker", false)
			current := *boot
			switch tc.name {
			case "changed disk":
				current.DiskID = strings.Repeat("3", 32)
			case "pending image":
				current.ImageUpdate = &spaceconfig.VMImageUpdate{Previous: boot.VM.Image, Target: filepath.Join(t.TempDir(), "target"), Bundle: "new", Phase: "prepared"}
			case "import":
				current.Import = &spaceconfig.ImportState{SHA256: strings.Repeat("1", 64), Size: 1}
			}
			if err := current.Save(); err != nil {
				t.Fatal(err)
			}
			controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
				if tc.name == "unavailable" {
					return vmhost.Instance{}, false, errors.New("cannot list instances")
				}
				return vmhost.Instance{Status: tc.status, StatusDetail: "host storage is low"}, tc.status != "", nil
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.name == "cancelled" {
				cancel()
			}
			cmd := &cobra.Command{}
			cmd.SetContext(ctx)
			if _, _, err := prepareRetainedUpgradeVM(cmd, boot); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("wrong refusal: %v", err)
			}
		})
	}
}

func TestSpaceUpgradeSelectedReadinessStopsOnReleasedProtocolRefusal(t *testing.T) {
	boot := retainedUpgradeFixture(t, "firecracker", false)
	deployControllerInfrastructure = func(context.Context, string, string, any, io.Writer, io.Writer) error {
		return nil
	}
	refused := &controller.ExitError{Status: 2, Message: fmt.Sprintf("controller protocol mismatch (client %d, controller %d)", controller.ProtocolVersion, controller.OlderProtocol)}
	pings := 0
	pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error {
		pings++
		return refused
	}
	err := deployRetainedUpgradeController(t.Context(), boot, io.Discard)
	if pings != 1 || !errors.Is(err, refused) || !strings.Contains(err.Error(), "with yoloctl v0.5.0 first") {
		t.Fatalf("readiness pings=%d, err=%v", pings, err)
	}
}

func TestSpaceUpgradeLateControllerFailuresRetainTheirPhase(t *testing.T) {
	lost := &controller.BeforeRequestError{Cause: fmt.Errorf("controller handshake: %w", io.EOF)}
	for _, phase := range []string{chatMigrateMethod, "box.inventory", boxDriftMethod, "lost mutation"} {
		t.Run(phase, func(t *testing.T) {
			boot := retainedUpgradeFixture(t, "lima", false)
			t.Setenv("YOLOCTL_DEBUG", "1")
			newCommand := upgradeDiagnosticCommand(t)
			t.Cleanup(bindCLITestLogger(t, io.Discard))
			ctx := withSpaceUpgradeDiagnostics(context.WithValue(t.Context(), spaceUpgradeKey{}, true), boot.Name)
			var screen bytes.Buffer
			lookups, failures := 0, 0
			controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
				lookups++
				return vmhost.Instance{Status: "Stopped"}, true, nil
			}
			var wantErr error = lost
			wantText := "Space fixture stopped during upgrade."
			if phase == "lost mutation" {
				wantErr = &controller.OutcomeUnknown{ID: "migration-receipt", Cause: io.EOF, Method: chatMigrateMethod, Space: boot.Name}
				wantText = "yoloctl space operation fixture migration-receipt"
			}
			const fatal = "time=\"2026-12-14T08:14:54+01:00\" level=fatal msg=\"instance `yolo-fixture` is stopped, run `limactl start yolo-fixture` to start the instance\""
			callControllerView = func(ctx context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				if req.Method == phase || phase == "lost mutation" && req.Method == chatMigrateMethod {
					failures++
					child := newCommand(ctx, fatal[:61], fatal[61:], "unrelated SSH detail", fatal)
					flush := attachControllerBridgeStderr(ctx, child, req, streams)
					defer flush()
					if err := child.Run(); err == nil {
						t.Fatal("limactl fixture should fail")
					}
					return wantErr
				}
				out := json.NewEncoder(streams.Out)
				switch req.Method {
				case upgradeDeclarationsMethod:
					return out.Encode(declarationUpgradeResult{})
				case chatMigrateMethod:
					return out.Encode(false)
				case "chat.status":
					return out.Encode(managedchat.Status{})
				case "box.inventory":
					return out.Encode([]controllerBoxView{{State: boxstate.Box{
						Name: "worker", Declaration: boxstate.DeclarationDeclared,
					}}})
				default:
					t.Fatalf("unexpected call %s", req.Method)
					return nil
				}
			}
			cmd := &cobra.Command{}
			cmd.SetContext(ctx)
			cmd.SetErr(&screen)
			cmd.SetOut(io.Discard)
			err := finishSpaceUpgrade(cmd, boot, spaceUpgradeVMResult{})
			if !errors.Is(err, wantErr) || !strings.Contains(err.Error(), wantText) || failures != 1 ||
				screen.String() != "unrelated SSH detail\n" || strings.Contains(err.Error(), "limactl start") {
				t.Fatalf("failure at %s: %v, %d calls, screen %q", phase, err, failures, screen.String())
			}
			if phase == "lost mutation" {
				if lookups != 0 || strings.Contains(err.Error(), "space upgrade fixture") {
					t.Fatalf("lost mutation gained recovery advice: %v, lookups=%d", err, lookups)
				}
			} else if lookups != 1 {
				t.Fatalf("no matching observation for %s: %d", phase, lookups)
			}
		})
	}
}

// Use the real client and drop the connection after the peer reads the
// request. This exercises the outcome shared by reads and mutations.
func dropUpgradeReply(t *testing.T, ctx context.Context, b *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO, submitted func()) error {
	t.Helper()
	client, peer := net.Pipe()
	done := make(chan error, 1)
	go func() {
		defer func() { _ = peer.Close() }()
		wire := controller.NewWire(peer, peer)
		hello, err := wire.Read()
		if err != nil {
			done <- err
			return
		}
		if err := wire.Write(hello); err != nil {
			done <- err
			return
		}
		frame, err := wire.Read()
		if err != nil {
			done <- err
			return
		}
		if frame.Request == nil || frame.Request.ID != req.ID || frame.Request.Method != req.Method {
			done <- errors.New("peer did not read the intended request")
			return
		}
		submitted()
		done <- nil
	}()
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: b.Bundle, Space: b.Name, Generation: b.Generation}
	err := controller.Call(ctx, client, hello, req, streams)
	if peerErr := <-done; peerErr != nil {
		t.Fatal(peerErr)
	}
	var lost *controller.OutcomeUnknown
	if !errors.As(err, &lost) || lost.ID != req.ID || lost.Method != req.Method {
		t.Fatalf("expected a lost reply from the client: %v", err)
	}
	return err
}

func TestSpaceUpgradeLostReadReplyUsesObservedStateWithoutReceipt(t *testing.T) {
	for _, tc := range []struct {
		method, state string
	}{
		{method: "chat.status", state: "stopped"},
		{method: "box.inventory", state: "stopped"},
		{method: "box.inspect", state: "stopped"},
		{method: boxDriftMethod, state: "stopped"},
		{method: "chat.status", state: "disk changed"},
		{method: "box.inventory", state: "running"},
		{method: boxDriftMethod, state: "cancelled"},
		{method: chatMigrateMethod, state: "stopped"},
	} {
		t.Run(tc.method+"/"+tc.state, func(t *testing.T) {
			boot := retainedUpgradeFixture(t, "lima", true)
			t.Cleanup(bindCLITestLogger(t, io.Discard))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			lookups, calls := 0, 0
			var requestID string
			controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
				if calls == 0 {
					return vmhost.Instance{Status: "Running"}, true, nil
				}
				lookups++
				if tc.state == "running" {
					return vmhost.Instance{Status: "Running"}, true, nil
				}
				if tc.state == "disk changed" {
					b := *boot
					b.DiskID = strings.Repeat("3", 32)
					if err := b.Save(); err != nil {
						t.Fatal(err)
					}
				}
				return vmhost.Instance{Status: "Stopped"}, true, nil
			}
			callControllerView = func(ctx context.Context, b *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				calls++
				requestID = req.ID
				return dropUpgradeReply(t, ctx, b, req, streams, func() {
					if tc.state == "cancelled" {
						cancel()
					}
				})
			}
			readRetainedChatInventory = func(ctx context.Context, _ *retainedChatReader, selected *spaceconfig.Bootstrap, _ bool, _ chatDataUpgradePlan, notice io.Writer) (chatUpgradeInventory, error) {
				return chatUpgradeInventory{}, controllerJSON(ctx, selected, "chat.status", nil, nil, new(managedchat.Status), notice)
			}
			var err error
			if tc.method == "chat.status" {
				err = runRetainedUpgrade(ctx, boot.Name, strings.NewReader("y\n"), io.Discard)
			} else {
				ctx = context.WithValue(ctx, spaceUpgradeKey{}, true)
				err = controllerJSON(ctx, boot, tc.method, nil, nil, new(any), io.Discard)
			}
			if calls != 1 || err == nil || !strings.Contains(err.Error(), requestID) || !strings.Contains(err.Error(), tc.method) {
				t.Fatalf("calls=%d, request=%s, result=%v", calls, requestID, err)
			}
			if tc.method == chatMigrateMethod {
				var lost *controller.OutcomeUnknown
				if lookups != 0 || !errors.As(err, &lost) || !errors.Is(err, io.EOF) ||
					!strings.Contains(err.Error(), "yoloctl space operation fixture "+requestID) ||
					strings.Contains(err.Error(), "yoloctl space upgrade") {
					t.Fatalf("mutation recovery changed: lookups=%d, err=%v", lookups, err)
				}
				return
			}
			if cliUncertain(err) || strings.Contains(err.Error(), "space operation") || strings.Contains(err.Error(), "space stop") {
				t.Fatalf("read got mutation or startup recovery: %v", err)
			}
			if tc.state == "cancelled" {
				if lookups != 0 || !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation lost or probed state: lookups=%d, err=%v", lookups, err)
				}
			} else if lookups != 1 || !errors.Is(err, io.EOF) {
				t.Fatalf("read did not preserve the cause and observe state: lookups=%d, err=%v", lookups, err)
			}
			hasStopAdvice := strings.Contains(err.Error(), "Space fixture stopped during upgrade. Run yoloctl space upgrade fixture again.")
			if hasStopAdvice != (tc.state == "stopped") {
				t.Fatalf("wrong stop advice for %s: %v", tc.state, err)
			}
		})
	}
}

func TestSpaceUpgradeObservesStopAfterSelectedDeployFails(t *testing.T) {
	for _, confirmed := range []bool{true, false} {
		t.Run(fmt.Sprintf("confirmed=%t", confirmed), func(t *testing.T) {
			boot := retainedUpgradeFixture(t, "lima", true)
			const fatal = "time=\"2026-12-14T08:14:54+01:00\" level=fatal msg=\"instance `yolo-fixture` is stopped, run `limactl start yolo-fixture` to start the instance\""
			bin := t.TempDir()
			script := `#!/bin/sh
case "$*" in
  *controller-internal*deploy)
    printf '%s' "$UPGRADE_FATAL_FIRST" >&2
    printf '%s\n' "$UPGRADE_FATAL_LAST" >&2
    printf '%s\n' 'unrelated deployment diagnostic' >&2
    exit 9
    ;;
  *) exit 1 ;;
esac
`
			if err := os.WriteFile(filepath.Join(bin, lima.DefaultBinary), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("UPGRADE_FATAL_FIRST", fatal[:61])
			t.Setenv("UPGRADE_FATAL_LAST", fatal[61:])
			t.Setenv("YOLOCTL_DEBUG", "1")
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			var screen, logs bytes.Buffer
			t.Cleanup(bindCLITestLogger(t, &logs))
			lookups, boots, deploys := 0, 0, 0
			controllerSpaceLookup = func(context.Context, string) (vmhost.Instance, bool, error) {
				lookups++
				if lookups == 1 || confirmed {
					return vmhost.Instance{Status: "Stopped"}, true, nil
				}
				return vmhost.Instance{}, false, errors.New("VM inventory unavailable")
			}
			newDeploymentVM = func() controllerDeploymentVM {
				return retainedUpgradeVM{t: t, boot: boot, record: func(string) {}, start: func() error {
					boots++
					return nil
				}}
			}
			deployControllerInfrastructure = func(ctx context.Context, space, action string, input any, out, errw io.Writer) error {
				deploys++
				return nativeInfrastructure(ctx, space, action, input, out, errw)
			}
			pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error {
				t.Fatal("pinged after failed deploy")
				return nil
			}
			callControllerView = func(context.Context, *spaceconfig.Bootstrap, controller.Request, controller.ClientIO) error {
				t.Fatal("read inventory after the selected controller failed to deploy")
				return nil
			}
			err := runRetainedUpgrade(t.Context(), boot.Name, strings.NewReader("y\n"), &screen)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 9 || !strings.Contains(err.Error(), "bring the selected controller online") ||
				lookups != 2 || boots != 1 || deploys != 1 {
				t.Fatalf("lookups=%d boots=%d deploys=%d err=%v", lookups, boots, deploys, err)
			}
			output := screen.String() + logs.String() + err.Error()
			if strings.Contains(output, "limactl start") || !strings.Contains(output, "unrelated deployment diagnostic") ||
				strings.Contains(output, "--update-controller") {
				t.Fatalf("unexpected diagnostics: %s", output)
			}
			hasStopAdvice := strings.Contains(err.Error(), "Space fixture stopped during upgrade. Run yoloctl space upgrade fixture again.")
			if hasStopAdvice != confirmed {
				t.Fatalf("wrong stop advice for confirmed=%v: %v", confirmed, err)
			}
		})
	}
}

// terminalDrainMarker is written to a test terminal after the run: darwin
// discards output the master has not read when the terminal closes, which
// would lose the last prompt, so the screen is read up to it first.
const terminalDrainMarker = "<terminal drained>"

// readTerminalToMarker reads master until terminalDrainMarker or an error.
func readTerminalToMarker(master io.Reader) <-chan string {
	read := make(chan string, 1)
	go func() {
		var screen []byte
		chunk := make([]byte, 4096)
		for !bytes.Contains(screen, []byte(terminalDrainMarker)) {
			n, err := master.Read(chunk)
			screen = append(screen, chunk[:n]...)
			if err != nil {
				break
			}
		}
		read <- string(screen)
	}()
	return read
}
