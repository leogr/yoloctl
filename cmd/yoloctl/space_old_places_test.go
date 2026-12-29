package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/creack/pty"
	"github.com/spf13/cobra"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spacelock"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// oldPlacesSpace is a space whose VM has its share at the path it has on the
// computer. The VM and its controller are played here; the command, the saved
// space and on Lima the VM's own file are real.
type oldPlacesSpace struct {
	t          *testing.T
	boot       *spaceconfig.Bootstrap
	status     string // of the VM; "" without one
	events     []string
	chatFails  error
	screen     string
	logs       bytes.Buffer
	noTerminal bool
}

func (s *oldPlacesSpace) record(event string) { s.events = append(s.events, event) }

func newOldPlacesSpace(t *testing.T, backend, status string) *oldPlacesSpace {
	t.Helper()
	oldTTY, oldInstance, oldInit, oldControl, oldWorkloads, oldGraceful := stdinIsTerminalFn, spaceOpenShellInstance, spaceOpenShellInitCommand, spaceStopControl, spaceStopWorkloads, gracefulVMStop
	media, find, remove, place, realMounts := prepareChatMedia, spaceDestroyFindInstance, spaceDestroyDelete, vmapi.SharePlace, configuredMounts
	t.Cleanup(func() {
		stdinIsTerminalFn, spaceOpenShellInstance, spaceOpenShellInitCommand, spaceStopControl, spaceStopWorkloads, gracefulVMStop = oldTTY, oldInstance, oldInit, oldControl, oldWorkloads, oldGraceful
		prepareChatMedia, spaceDestroyFindInstance, spaceDestroyDelete, vmapi.SharePlace = media, find, remove, place
	})
	s := &oldPlacesSpace{t: t, boot: retainedUpgradeFixture(t, backend, false), status: status}
	t.Cleanup(bindCLITestLogger(t, &s.logs))
	stdinIsTerminalFn = func(io.Reader) bool { return !s.noTerminal }
	spaceUpgradeVMInteractive = vmRepairInteractive
	vmapi.SharePlace = func(share string) string { return "/mnt/host/" + filepath.Base(share) }
	s.boot.Mounts = []spaceconfig.Mount{{Source: canonicalTempDir(t), Writable: true}}
	if err := s.boot.Save(); err != nil {
		t.Fatal(err)
	}

	mounts := []vmhost.Mount{{Location: s.boot.Mounts[0].Source, Writable: true}}
	setMounts := func(_ string, m []vmhost.Mount) error { mounts = m; return nil }
	configuredMounts = func(string) ([]vmhost.Mount, error) {
		if s.status == "" {
			return nil, fs.ErrNotExist
		}
		return mounts, nil
	}
	if backend == "lima" {
		configuredMounts, setMounts = realMounts, vmhost.New().SetInstanceMounts
		if err := setMounts(s.boot.Name, mounts); err != nil {
			t.Fatal(err)
		}
	} else {
		stubDefaultImage(t, s.boot.VM.Image, nil)
	}
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
    list*) printf '{"name":"yolo-fixture","status":"Running"}\n' ;;
    disk*) printf '{"name":"%s"}\n' "$4" ;;
    *provision-state | *chat-profile*) echo absent ;;
    *ActiveState*) echo inactive ;;
    *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	lookup := func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: s.status}, s.status != "", nil
	}
	controllerSpaceLookup, lookupDeploymentVM, spaceOpenShellInstance, spaceDestroyFindInstance = lookup, lookup, lookup, lookup
	spaceOpenShellInitCommand = func(ctx context.Context, _ string, _ ...string) *exec.Cmd { return exec.CommandContext(ctx, "true") }
	newDeploymentVM = func() controllerDeploymentVM {
		return struct {
			oldPlacesVM
			mountSetter
		}{oldPlacesVM{s: s}, setMounts}
	}
	prepareChatMedia = func(context.Context) error { return nil }
	spaceDestroyDelete = func(context.Context, string, bool) error { return s.removeVM() }
	recreateCompatibleSpace = executeCompatibleSpaceRecreate
	if backend != "lima" {
		recreateCompatibleSpace = s.replaceImage
	}
	installControllerBinary = func(context.Context, string) error { s.record("install"); return nil }
	deployControllerInfrastructure = func(context.Context, string, string, any, io.Writer, io.Writer) error { return nil }
	pingDeployedController = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error { return nil }
	spaceStopControl = func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error { return nil }
	spaceStopWorkloads = func(context.Context, string, io.Writer, stopWorkloadsRequest) error { return nil }
	gracefulVMStop = func(context.Context, string) error {
		s.record("stop the VM")
		s.status = "Stopped"
		return nil
	}
	readRetainedChatInventory = func(_ context.Context, _ *retainedChatReader, selected *spaceconfig.Bootstrap, participants bool, _ chatDataUpgradePlan, _ io.Writer) (chatUpgradeInventory, error) {
		if s.status != "Running" {
			t.Fatal("looked into a stopped VM")
		}
		if !participants {
			s.record("look at the chat")
		}
		return chatUpgradeInventory{Plan: chatDataUpgradePlan{Disk: selected.DiskID}}, s.chatFails
	}
	callControllerView = s.controller
	return s
}

func (s *oldPlacesSpace) removeVM() error {
	s.record("remove the VM")
	s.status = ""
	return nil
}

// replaceImage is space recreate --force --update-vm-image without its files.
func (s *oldPlacesSpace) replaceImage(cmd *cobra.Command, boot *spaceconfig.Bootstrap) error {
	unlock, err := spacelock.Acquire(cmd.Context(), boot.Name, true)
	if err != nil {
		return err
	}
	defer unlock()
	bundle, err := controller.ExecutableIdentity()
	if err != nil {
		return err
	}
	return replaceSpaceImage(askAboutFolders(cmd), boot, "", false, bundle, io.Discard, imageUpdateOps{
		resolve: func(context.Context, string, string) (string, error) { return spaceImages.PublishedImage() },
		remove:  func(context.Context, string, io.Writer) error { return s.removeVM() },
		start: func(ctx context.Context, boot *spaceconfig.Bootstrap, errw io.Writer) error {
			return startControllerSpaceImpl(ctx, boot, true, nil, errw)
		},
		save: (*spaceconfig.Bootstrap).Save,
	})
}

func fixtureTemplateWithDisk(id string) []byte {
	return lima.TemplateWithAccountDisk(nil, id, false)
}

type mountSetter func(string, []vmhost.Mount) error

func (f mountSetter) SetInstanceMounts(space string, m []vmhost.Mount) error { return f(space, m) }

type oldPlacesVM struct {
	controllerDeploymentVM
	s *oldPlacesSpace
}

func (v oldPlacesVM) RequireAccountDisk(context.Context, string, string) error    { return nil }
func (v oldPlacesVM) SetAccountDisk(string, string, bool) error                   { return nil }
func (v oldPlacesVM) SetResources(context.Context, string, vmapi.Resources) error { return nil }
func (v oldPlacesVM) Start(context.Context, string) error {
	v.s.record("boot with the " + map[bool]string{true: "old", false: "new"}[v.s.oldPlaces()] + " places")
	v.s.status = "Running"
	return nil
}

func (v oldPlacesVM) CreateWithSpec(_ context.Context, space string, spec vmhost.Spec) error {
	v.s.status = "Stopped"
	if v.s.boot.VM.Backend == "lima" {
		path, err := lima.InstanceConfigPath(space)
		if err == nil {
			err = os.WriteFile(path, fixtureTemplateWithDisk(""), 0o600)
		}
		if err != nil {
			return err
		}
	}
	return newDeploymentVM().SetInstanceMounts(space, spec.Mounts)
}

// controller plays this build's controller on the new VM, with one box.
func (s *oldPlacesSpace) controller(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
	out := json.NewEncoder(streams.Out)
	switch req.Method {
	case "chat.status":
		return out.Encode(managedchat.Status{})
	case upgradeDeclarationsMethod:
		return out.Encode(declarationUpgradeResult{})
	case chatMigrateMethod:
		return out.Encode(false)
	case "box.inventory":
		cfg := &agentbox.Config{Name: "blog", Space: s.boot.Name}
		return out.Encode([]controllerBoxView{{Config: cfg, State: boxstate.Box{Name: cfg.Name, Space: cfg.Space, Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeMissing, Session: boxstate.SessionInfo{State: boxstate.SessionNone}}}})
	case boxDriftMethod:
		return out.Encode([]boxDriftView{{Name: "blog", Drift: boxstate.DriftNeedsCreate, Upgrade: &upgradeTarget{}}})
	}
	s.t.Errorf("unexpected request %s", req.Method)
	return nil
}

// run runs yoloctl space with args at a terminal, which gives one line at a time.
func (s *oldPlacesSpace) run(answers string, args ...string) error {
	s.t.Helper()
	s.events = nil
	s.logs.Reset()
	master, slave, err := pty.Open()
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = master.Close(); _ = slave.Close() }()
	screen := readTerminalToMarker(master)
	cmd := newClientRootCmd()
	cmd.SetArgs(append([]string{"space"}, args...))
	cmd.SetIn(iotest.OneByteReader(strings.NewReader(answers)))
	cmd.SetOut(io.Discard)
	cmd.SetErr(slave)
	err = cmd.ExecuteContext(s.t.Context())
	if _, err := io.WriteString(slave, terminalDrainMarker); err != nil {
		s.t.Fatal(err)
	}
	s.screen = strings.TrimSuffix(strings.ReplaceAll(<-screen, "\r\n", "\n"), terminalDrainMarker)
	return err
}

func (s *oldPlacesSpace) said() string { return s.screen + s.logs.String() }

func (s *oldPlacesSpace) oldPlaces() bool {
	s.t.Helper()
	old, err := sharesAtOldPlaces(s.boot.Name)
	if err != nil {
		s.t.Fatal(err)
	}
	return old
}

func (s *oldPlacesSpace) selected() string {
	s.t.Helper()
	boot, err := spaceconfig.LoadBootstrap(s.boot.Name)
	if err != nil {
		s.t.Fatal(err)
	}
	return boot.Bundle
}

const (
	oldPlacesQuestion = "This space's VM was made by an older yoloctl: this build keeps shared folders at other places inside the VM. " +
		"Recreate VM fixture now? Accounts, conversations, box settings and host workdirs stay. Running sessions stop. Ephemeral workdirs, container images, each box’s .cache, files in memory (tmpfs) and files stored only in containers are lost. " +
		"The requested operation then continues. Start boxes afterwards. [y/N]: "
	oldPlacesSentence = "Space fixture stays on its current build: this build keeps shared folders at other places inside the VM, so it needs a new VM. " +
		"Run yoloctl space upgrade fixture in a terminal and answer yes to the VM recreation question."
)

// everyOldPlacesSpace runs test for both backends, with the space on and off.
func everyOldPlacesSpace(t *testing.T, test func(*testing.T, *oldPlacesSpace)) {
	for _, backend := range []string{"lima", "firecracker"} {
		for _, status := range []string{"Running", "Stopped"} {
			t.Run(backend+"/"+status, func(t *testing.T) { test(t, newOldPlacesSpace(t, backend, status)) })
		}
	}
}

// One question, and a yes makes the VM new. A stopped VM is started once, as its
// own build knows it, for the look at the chat. The next upgrade asks nothing.
func TestSpaceUpgradeMakesAVMAtOldPlacesNew(t *testing.T) {
	everyOldPlacesSpace(t, func(t *testing.T, s *oldPlacesSpace) {
		want := []string{"look at the chat", "stop the VM", "remove the VM", "boot with the new places", "install"}
		if s.status == "Stopped" {
			want = append([]string{"boot with the old places"}, want...)
		}
		if s.boot.VM.Backend != "lima" {
			want = slices.DeleteFunc(want, func(event string) bool { return event == "stop the VM" }) // replaceImage plays it
		}
		err := s.run("y\n", "upgrade", "fixture")
		if err != nil || !slices.Equal(slices.Compact(s.events), want) || s.oldPlaces() || s.selected() == s.boot.Bundle {
			t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
		}
		if !strings.Contains(s.screen, chatUploadsVMSentence("fixture")+"\n"+oldPlacesQuestion) || strings.Count(s.said(), "[y/N]") != 1 {
			t.Errorf("asked\n%s", s.screen)
		}
		if !strings.Contains(s.said(), "yoloctl box start blog --space fixture") {
			t.Errorf("the box isn't named\n%s", s.said())
		}
		if s.boot.VM.Backend != "lima" {
			return // the drain isn't played
		}
		if err := s.run("", "upgrade", "fixture"); err != nil || strings.Contains(s.said(), "[y/N]") || slices.Contains(s.events, "remove the VM") {
			t.Errorf("the next one: %v\n%q\n%s", err, s.events, s.said())
		}
	})
}

// Without a yes there is one end, and nothing was started, stopped or selected.
func TestSpaceUpgradeWithoutAYesKeepsTheVM(t *testing.T) {
	everyOldPlacesSpace(t, func(t *testing.T, s *oldPlacesSpace) {
		status := s.status
		for answer, name := range map[string]string{"n\n": "no", "\n": "Enter", "": "no answer", "y\n": "no terminal"} {
			s.noTerminal = name == "no terminal"
			err := s.run(answer, "upgrade", "fixture")
			if err == nil || errorText(err) != oldPlacesSentence || !IsUserError(err) || strings.Contains(s.screen, oldPlacesQuestion) == s.noTerminal {
				t.Errorf("%s: %v\n%s", name, err, s.said())
			}
			if len(s.events) != 0 || s.status != status || !s.oldPlaces() || s.selected() != s.boot.Bundle {
				t.Errorf("%s changed: %q, %s, build %s", name, s.events, s.status, s.selected())
			}
		}
	})
}

// Another build alone can't take the space. It names the upgrade.
func TestSpaceStartWithAnotherBuildNamesTheUpgrade(t *testing.T) {
	everyOldPlacesSpace(t, func(t *testing.T, s *oldPlacesSpace) {
		status := s.status
		err := s.run("y\n", "start", "fixture", "--update-controller")
		if err == nil || errorText(err) != oldPlacesSentence || strings.Contains(s.said(), "[y/N]") || len(s.events) != 0 || s.status != status || !s.oldPlaces() || s.selected() != s.boot.Bundle {
			t.Errorf("%v\n%q\n%s", err, s.events, s.said())
		}
	})
}

// A space whose VM is gone, as after an interrupted replacement, gets one.
func TestASpaceWithoutAVMHasNoOldPlaces(t *testing.T) {
	s := newOldPlacesSpace(t, "lima", "")
	path, err := lima.InstanceConfigPath(s.boot.Name)
	if err == nil {
		err = os.Remove(path)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := s.run("", "start", "fixture", "--update-controller"); err != nil || !slices.Equal(s.events, []string{"boot with the new places", "install"}) {
		t.Errorf("%v\n%q\n%s", err, s.events, s.said())
	}
}

// A chat that can't be read ends the upgrade after the yes. The old VM stays.
func TestAnUnreadableChatKeepsTheVMAtOldPlaces(t *testing.T) {
	everyOldPlacesSpace(t, func(t *testing.T, s *oldPlacesSpace) {
		s.chatFails = errors.New("the chat can't be read")
		if err := s.run("y\n", "upgrade", "fixture"); !errors.Is(err, s.chatFails) || slices.Contains(s.events, "remove the VM") || !s.oldPlaces() || s.selected() != s.boot.Bundle {
			t.Errorf("%v\n%q\n%s", err, s.events, s.said())
		}
	})
}

// A replacement that was interrupted is finished as before. Its upgrade asks for
// no yes that it would refuse.
func TestAPendingVMImageUpdateComesBeforeTheOldPlaces(t *testing.T) {
	s := newOldPlacesSpace(t, "firecracker", "Running")
	s.boot.ImageUpdate = &spaceconfig.VMImageUpdate{Previous: s.boot.VM.Image, Target: filepath.Join(t.TempDir(), "new"), Bundle: "new", Phase: "prepared"}
	if err := s.boot.Save(); err != nil {
		t.Fatal(err)
	}
	checkCommandVMCompatibility = checkRunningSpaceVMCompatibility
	for _, args := range [][]string{{"upgrade", "fixture"}, {"start", "fixture", "--update-controller"}} {
		if err := s.run("y\n", args...); err == nil || err.Error() != vmhost.PendingImageUpdate(s.boot).Error() || strings.Contains(s.said(), "[y/N]") || len(s.events) != 0 {
			t.Errorf("%s: %v\n%q\n%s", args[0], err, s.events, s.said())
		}
	}
}
