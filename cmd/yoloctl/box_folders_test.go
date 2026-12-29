package main

import (
	"bytes"
	"context"
	"crypto/rand"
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

	"github.com/spf13/cobra"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// unavailable is the message for a box's folder that is gone.
func unavailable(box, folder, space string) string {
	return fmt.Sprintf("box %[1]s: %[2]q is unavailable in space %[3]s. Check that it's in place on the computer.\n%[4]s\n"+
		"  If you replaced or restored the shared folder itself while the space was running, restart the space on the computer when it's safe to stop all its boxes: yoloctl space stop %[3]s && yoloctl space start %[3]s", box, folder, space, movedOnPurpose(box, space))
}

func movedOnPurpose(box, space string) string {
	return fmt.Sprintf("  If you moved the project and the box still has the old path saved, update it for the next start with: yoloctl box edit %s --space %s", box, space)
}

// showsEachLine reports whether shown has every line of the message that often,
// whatever its indentation there.
func showsEachLine(shown, message string, times int) bool {
	for line := range strings.Lines(message) {
		if strings.Count(shown, strings.TrimSpace(line)) != times {
			return false
		}
	}
	return true
}

// checkFolders records what is opened before a start, and refuses one folder.
func checkFolders(t *testing.T, refused string, err error) *[]string {
	t.Helper()
	previous := container.CheckFolderFn
	t.Cleanup(func() { container.CheckFolderFn = previous })
	var asked []string
	container.CheckFolderFn = func(_ context.Context, _ *spaceconfig.Config, folder string, _ bool) error {
		asked = append(asked, folder)
		if folder == refused {
			return err
		}
		return nil
	}
	return &asked
}

func folderBox(workdir string, mounts ...agentbox.Mount) *agentbox.Config {
	return &agentbox.Config{
		Name: "web", Space: "work", Image: "img:1", Agent: account.None, Account: account.None, Mounts: mounts,
		Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: workdir, Canonical: workdir},
	}
}

// Every shared folder is opened below its share before anything is saved, built
// or stopped. The numbers are the rows of the design's table.
func TestAStartAsksForEveryFolderFirst(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	log := fakeVMCommands(t)
	code := canonicalTempDir(t)
	app, data, lib := filepath.Join(code, "app"), filepath.Join(code, "data"), filepath.Join(code, "lib")
	saveSpaceForTest(t, "work", code, spaceconfig.Mount{Source: code, Writable: true}, spaceconfig.Mount{Source: lib})
	gone := func(folder string) error { return &container.FolderError{Path: folder} }
	for _, test := range []struct {
		row      string
		refused  string
		saved    bool
		writeLib bool
		want     string
		asked    []string
	}{
		{"1 and 10", "", true, false, "", []string{app, data, lib}},
		{"13", "", true, true, "needs write access but its space \"work\" mount grant is read-only", []string{app, data}},
		{"19, the workdir", app, true, false, unavailable("web", app, "work"), []string{app}},
		{"19, a further folder", data, true, false, unavailable("web", data, "work"), []string{app, data}},
		{"21b", data, false, false, unavailable("web", data, "work"), []string{app, data}},
	} {
		t.Run(test.row, func(t *testing.T) {
			asked := checkFolders(t, test.refused, gone(test.refused))
			cfg := folderBox(app, agentbox.Mount{Source: data, Target: "/data"}, agentbox.Mount{Source: lib, Target: "/lib", ReadOnly: !test.writeLib})
			if !test.saved { // the account belongs to the checks of a new box
				cfg.Account = account.None
			}
			_, err := validateAgentboxRuntime(context.Background(), container.New("work"), cfg, test.saved)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !IsUserError(err) || !strings.Contains(err.Error(), test.want)) {
				t.Errorf("refusal = %v, want %q", err, test.want)
			}
			if !slices.Equal(*asked, test.asked) {
				t.Errorf("opened %q, want %q", *asked, test.asked)
			}
			if commands, err := os.ReadFile(log); err == nil && len(commands) != 0 {
				t.Errorf("commands ran in the VM before:\n%s", commands)
			}
		})
	}
}

// Rows 11 and 12: a further folder that later became a symlink keeps its saved
// path. The start opens that one, or not at all.
func TestAStartKeepsTheSavedPathOfAFurtherFolder(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fakeVMCommands(t)
	code := canonicalTempDir(t)
	data := filepath.Join(code, "data")
	saveSpaceForTest(t, "work", code)
	if err := errors.Join(os.Mkdir(filepath.Join(code, "real"), 0o755), os.Symlink("real", data)); err != nil {
		t.Fatal(err)
	}
	asked := checkFolders(t, "", nil)
	cfg := folderBox(code, agentbox.Mount{Source: data, Target: "/data"})
	prep, err := validateAgentboxRuntime(context.Background(), container.New("work"), cfg, true)
	if err != nil || prep.normalized || cfg.Mounts[0].Source != data || !slices.Contains(*asked, data) {
		t.Fatalf("the box now names %s, changed %v, opened %q: %v", cfg.Mounts[0].Source, prep.normalized, *asked, err)
	}
}

// The image build lies between a rebuild's check and its new container, so the
// folders are opened again after it. On a refusal the old container stays.
func TestRebuildAsksForTheFoldersAgainAfterTheBuild(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fakeVMCommands(t)
	code := canonicalTempDir(t)
	saveSpaceForTest(t, "work", code)
	built := false
	ctx := agentboximage.WithPreparedImage(t.Context(), func(context.Context, agentboximage.PreparedContext) (agentboximage.RuntimeImage, bool, error) {
		built = true
		return agentboximage.RuntimeImage{Reference: "img:1"}, true, nil
	})
	checkFolders(t, code, &container.FolderError{Path: code, Link: code, Target: "/private/app", Share: "/code"})
	c, inner := container.New("work"), &fakeManagedInner{}
	_, err := runRebuild(ctx, nil, io.Discard, c, folderBox(code), agentbox.LiveInspector{Client: c}, inner, nil)
	if !built || len(inner.calls) != 0 {
		t.Errorf("built %v, container calls %v", built, inner.calls)
	}
	want := "box web: the symlink " + code + " points to \"/private/app\". yoloctl follows only relative symlinks that stay inside the shared folder /code. Put the folder back in its place.\n" + movedOnPurpose("web", "work")
	if err == nil || !IsUserError(err) || err.Error() != want {
		t.Errorf("rebuild = %v", err)
	}
}

// Row 20: recreate opens the folders before anything of the old container goes.
func TestRecreateAsksForTheFoldersBeforeTheOldContainerGoes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	log := fakeVMCommands(t)
	code := canonicalTempDir(t)
	saveSpaceForTest(t, "work", code)
	cfg := folderBox(code)
	cfg.ID = "11111111111111111111111111111111"
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	inner, previous := &fakeManagedInner{}, directRecreateApplier
	t.Cleanup(func() { directRecreateApplier = previous })
	directRecreateApplier = func(*container.Client, io.Writer) agentbox.Applier { return inner }
	recreate := func() error {
		return runStartCommand(t, newAgentboxRecreateCmd(), []string{"web", "--space", "work", "--force", "--no-attach", "--no-autoupdate"}).err
	}
	checkFolders(t, code, &container.FolderError{Path: code})
	want := unavailable("web", code, "work")
	if err := recreate(); err == nil || !IsUserError(err) || err.Error() != want {
		t.Errorf("recreate = %v", err)
	}
	commands, err := os.ReadFile(log)
	if len(inner.calls) != 0 || err == nil && len(commands) != 0 {
		t.Errorf("container calls %v, commands in the VM (%v):\n%s", inner.calls, err, commands)
	}
	checkFolders(t, "", nil)
	if err := recreate(); err != nil || !slices.Equal(inner.calls, []string{"recreate"}) {
		t.Errorf("with the folder back: %v, container calls %v", err, inner.calls)
	}
}

// The upgrade changes the form of the settings. A share that isn't there
// concerns only the start of its box, not the upgrade of the others.
func TestUpgradeAsksOnlyWhetherAFolderIsGranted(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fakeVMCommands(t)
	code := canonicalTempDir(t)
	saveSpaceForTest(t, "work", code)
	asked := checkFolders(t, code, errors.New("not mounted"))
	cfg := folderBox(code)
	if err := validateUpgradeDeclaration(t.Context(), cfg); err != nil && strings.Contains(err.Error(), "mounted") || len(*asked) != 0 {
		t.Errorf("the upgrade opened %q: %v", *asked, err)
	}
	cfg.Workdir.Source, cfg.Workdir.Canonical = "/not/shared", "/not/shared"
	if err := validateUpgradeDeclaration(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "is not under any mount grant") {
		t.Errorf("a folder that isn't granted: %v", err)
	}
}

// Row 21: a new box's workdir is made only where the space shares it.
func TestANewWorkdirIsMadeOnlyInAShare(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	code, outside := canonicalTempDir(t), canonicalTempDir(t)
	saveSpaceForTest(t, "work", code)
	if _, err := resolveHostWorkdir(t.Context(), "work", filepath.Join(outside, "new"), true); err == nil || !IsUserError(err) || !strings.Contains(err.Error(), "yoloctl space mount add work "+outside) {
		t.Errorf("outside a share: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(outside, "new")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("it was made outside a share: %v", err)
	}
	previous := container.MakeFolderFn
	t.Cleanup(func() { container.MakeFolderFn = previous })
	container.MakeFolderFn = func(context.Context, *spaceconfig.Config, string) error {
		return &container.FolderError{Path: filepath.Join(code, "new"), Share: code, NotLive: true}
	}
	if _, err := resolveHostWorkdir(t.Context(), "work", filepath.Join(code, "new"), true); err == nil || !strings.HasPrefix(err.Error(), "workdir ("+code+"/new) is shared with space work, but the shared folder "+code+" isn't in the VM") {
		t.Errorf("a share that isn't mounted: %v", err)
	}
}

// Row 21, in a space without a chat room: the host asks for a preview before
// the command itself makes the new workdir.
func TestAPreviewLetsTheNewWorkdirBeMadeLater(t *testing.T) {
	previousCheck, previousMake := container.CheckFolderFn, container.MakeFolderFn
	t.Cleanup(func() { container.CheckFolderFn, container.MakeFolderFn = previousCheck, previousMake })
	for name, command := range map[string]func(args ...string) (*cobra.Command, []string){
		"create": func(args ...string) (*cobra.Command, []string) {
			return newAgentboxCreateCmd(), append([]string{"web", "--agent", "none", "--account", "none"}, args...)
		},
		"copy": func(args ...string) (*cobra.Command, []string) {
			return newAgentboxCopyCmd(), append([]string{"source", "web"}, args...)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			fakeVMCommands(t)
			stubStoppedSpaceResolver(t)
			code, outside := canonicalTempDir(t), canonicalTempDir(t)
			saveSpaceForTest(t, "work", code)
			source := folderBox(code)
			source.Name = "source"
			if err := source.Save(); err != nil {
				t.Fatal(err)
			}
			live := true
			container.CheckFolderFn = func(_ context.Context, _ *spaceconfig.Config, folder string, _ bool) error {
				if !live {
					return &container.FolderError{Path: folder, Share: code, NotLive: true}
				}
				if _, err := os.Stat(folder); err != nil {
					return &container.FolderError{Path: folder}
				}
				return nil
			}
			container.MakeFolderFn = func(_ context.Context, _ *spaceconfig.Config, folder string) error { return os.MkdirAll(folder, 0o755) }
			run := func(preview bool, args ...string) error {
				cmd, all := command(append(args, "--space", "work", "--manifest-only")...)
				cmd.SetContext(context.WithValue(t.Context(), teamBoxPreviewKey{}, preview))
				_, _, err := execCmd(t, cmd, "", all...)
				return err
			}
			fresh, missing := filepath.Join(code, "new"), filepath.Join(code, "data")
			for _, refused := range []struct {
				want string
				live bool
				args []string
			}{
				{unavailable("web", missing, "work"), true, []string{"--workdir", fresh, "--mount", missing + ":/data"}},
				{"is not under any mount grant", true, []string{"--workdir", filepath.Join(outside, "new")}},
				{"isn't in the VM", false, []string{"--workdir", fresh}},
			} {
				live = refused.live
				if err := run(true, refused.args...); err == nil || !IsUserError(err) || !strings.Contains(err.Error(), refused.want) {
					t.Errorf("preview of %q = %v, want %q", refused.args, err, refused.want)
				}
			}
			live = true
			if err := run(true, "--workdir", fresh); err != nil {
				t.Errorf("preview: %v", err)
			}
			if _, err := os.Lstat(fresh); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the preview made the workdir: %v", err)
			}
			if err := run(false, "--workdir", fresh); err != nil {
				t.Errorf("the command: %v", err)
			}
			saved, err := agentbox.Load("work", "web")
			if err != nil || saved.Workdir.MountSource() != fresh {
				t.Errorf("saved %+v: %v", saved, err)
			}
			if st, err := os.Stat(fresh); err != nil || !st.IsDir() {
				t.Errorf("the command did not make the workdir: %v", err)
			}
		})
	}
}

// A file in the place of the workdir is told before a box is saved, and while an
// old container is still there. A further mount may be a file.
func TestAFileIsNoWorkdir(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fakeVMCommands(t)
	code := canonicalTempDir(t)
	file := filepath.Join(code, "app")
	saveSpaceForTest(t, "work", code)
	previous := container.CheckFolderFn
	t.Cleanup(func() { container.CheckFolderFn = previous })
	container.CheckFolderFn = func(_ context.Context, _ *spaceconfig.Config, folder string, dir bool) error {
		if folder == file && dir {
			return &container.FolderError{Path: folder, File: true}
		}
		return nil
	}
	for _, test := range []struct {
		what  string
		cfg   *agentbox.Config
		saved bool
		want  string
	}{
		{"its workdir", folderBox(file), true, unavailable("web", file, "work")},
		{"a further mount", folderBox(code, agentbox.Mount{Source: file, Target: "/app"}), true, ""},
		{"a new box", folderBox(file), false, unavailable("web", file, "work")},
	} {
		if !test.saved { // the account belongs to the checks of a new box
			test.cfg.Account = account.None
		}
		for _, preview := range []bool{false, true} { // it lets only a missing workdir pass
			ctx := context.WithValue(t.Context(), teamBoxPreviewKey{}, preview)
			_, err := validateAgentboxRuntime(ctx, container.New("work"), test.cfg, test.saved)
			if test.want == "" && err != nil || test.want != "" && (err == nil || !IsUserError(err) || err.Error() != test.want) {
				t.Errorf("%s, preview %v: %v", test.what, preview, err)
			}
		}
	}
}

// The start itself says the same as every other command.
func TestARefusedStartSaysWhatIsInTheWay(t *testing.T) {
	setupExistingStartFixture(t, "none")
	cfg, err := agentbox.Load("default", "coder")
	if err != nil {
		t.Fatal(err)
	}
	app := cfg.Workdir.MountSource()
	checkFolders(t, app, &container.FolderError{Path: app})
	root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
	box := &cobra.Command{Use: "box"}
	box.AddCommand(newAgentboxStartCmd())
	root.AddCommand(box)
	out := runStartCommand(t, root, []string{"box", "start", "coder", "--space", "default", "--no-autoupdate", "--no-attach"})
	want := unavailable("coder", app, "default")
	if out.err == nil || out.err.Error() != want {
		t.Errorf("start = %v, want %q", out.err, want)
	}
}

// One box whose folder is gone does not keep the others from their upgrade.
// First its chat data is moved like theirs.
func TestTheChatMoveGoesOnPastAMissingFolder(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fakeVMCommands(t)
	code := canonicalTempDir(t)
	saveSpaceForTest(t, "work", code)
	checkFolders(t, code, &container.FolderError{Path: code})
	outside := folderBox("/not/shared")
	for _, test := range []struct {
		cfg   *agentbox.Config
		moved bool
	}{{folderBox(code), true}, {outside, false}} {
		moved := false
		ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return nil })
		ctx = context.WithValue(ctx, warmKey{}, &imageWarmState{enabled: true, entries: map[string]warmImage{}})
		err := applyChatDataUpgrade(ctx, container.New("work"), []*agentbox.Config{test.cfg}, controller.EffectIntent{}, nil, func() error { moved = true; return nil })
		if moved != test.moved || (err == nil) != test.moved {
			t.Errorf("%s: moved %v: %v", test.cfg.Workdir.Canonical, moved, err)
		}
	}
}

// Then the boxes that are fine get their new containers, and the list at the
// end names the other one.
func TestTheUpgradeGoesOnPastAMissingFolder(t *testing.T) {
	refusal := unavailable("alpha", "/code/app", "test")
	boxes := []boxstate.Box{upgradeTestBox("alpha", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent), upgradeTestBox("beta", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)}
	for _, test := range []struct {
		failure *controller.ExitError
		want    []string
		says    string
	}{
		{&controller.ExitError{Status: exitUser, Remedy: controller.FolderRemedy, Outcome: refusal}, []string{"alpha", "beta"}, "1 box action completed, 1 outstanding"},
		{&controller.ExitError{Status: exitUser, Outcome: "another refusal"}, []string{"alpha"}, "0 box actions completed before alpha"},
		{&controller.ExitError{Status: exitUser, State: "uncertain", Remedy: controller.FolderRemedy}, []string{"alpha"}, "0 box actions completed before alpha"},
	} {
		var logs bytes.Buffer
		restore := bindCLITestLogger(t, &logs)
		var recreated, stopped []string
		ops := spaceUpgradeOps{
			sessionRestartOffer: sessionRestartOffer{
				interactive: true, in: strings.NewReader("all\n"), errw: io.Discard,
				inventory: func(context.Context) ([]boxstate.Box, error) { return boxes, nil },
				drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
					var views []boxDriftView
					for _, box := range boxes {
						if slices.Contains(names, box.Name) {
							views = append(views, upgradeTestDrift(t, box, boxstate.DriftNeedsRecreate))
						}
					}
					return views, nil
				},
			},
			room: upgradeNoRoom,
			recreate: func(_ context.Context, r spaceUpgradeRow) error {
				recreated = append(recreated, r.box.Name)
				if r.box.Name == "alpha" {
					return test.failure
				}
				return nil
			},
			stop: func(_ context.Context, target upgradeFinalStopTarget) (upgradeFinalStopResult, error) {
				stopped = append(stopped, target.Name)
				return upgradeFinalStopResult{}, nil
			},
		}
		err := runSpaceUpgrade(t.Context(), "test", ops)
		restore()
		if !slices.Equal(recreated, test.want) || err == nil || !strings.Contains(err.Error(), test.says) {
			t.Errorf("%+v: recreated %q: %v", test.failure, recreated, err)
		}
		if test.failure.State == "" && len(test.want) == 2 && (!slices.Equal(stopped, []string{"alpha"}) || !showsEachLine(logs.String(), refusal, 1)) {
			t.Errorf("stopped %q, shown:\n%s", stopped, &logs)
		}
	}
}

// The refusal of a real recreate reaches the upgrade on the worker's own way, as
// one that keeps no other box waiting, and is shown once there and once at the end.
func TestTheUpgradeGoesOnAfterAWorkersFolderRefusal(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fakeVMCommands(t)
	code := canonicalTempDir(t)
	saveSpaceForTest(t, "work", code)
	cfg := folderBox(code)
	cfg.ID = "11111111111111111111111111111111"
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	checkFolders(t, code, &container.FolderError{Path: code})
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "work", Generation: "generation"}
	server := controller.Server{Hello: hello, Operations: controllerOperations, Receipts: controller.Receipts{Dir: t.TempDir()}}
	server.Execute = func(ctx context.Context, _ controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
		cmd := newAgentboxRecreateCmd()
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs([]string{req.Args[0], "--space", "work", "--force", "--no-attach", "--no-autoupdate"})
		var wire bytes.Buffer
		log := prettylog.New(&wire, prettylog.Options{Format: prettylog.FormatWire, Verbosity: prettylog.Normal})
		err := finishMissingBoxWorker(log, cmd.ExecuteContext(ctx))
		if closeErr := log.Close(); closeErr != nil {
			return 2, closeErr
		}
		for _, record := range readCLIRecords(t, &wire) {
			if err := streams.Log.Handle(ctx, record); err != nil {
				return 2, err
			}
		}
		return controllerInternalStatus(streams.Err, err), nil
	}
	boxes := []boxstate.Box{upgradeTestBox("web", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent), upgradeTestBox("xenon", boxstate.RuntimeRunning, boxstate.SessionBuildCurrent)}
	var shown bytes.Buffer
	defer bindCLITestLogger(t, &shown)()
	recreated := false
	err := runSpaceUpgrade(t.Context(), "work", spaceUpgradeOps{
		sessionRestartOffer: sessionRestartOffer{
			interactive: true, in: strings.NewReader("all\n"), errw: io.Discard,
			inventory: func(context.Context) ([]boxstate.Box, error) { return boxes, nil },
			drift: func(_ context.Context, names []string) ([]boxDriftView, error) {
				var views []boxDriftView
				for _, box := range boxes {
					if slices.Contains(names, box.Name) {
						views = append(views, upgradeTestDrift(t, box, boxstate.DriftNeedsRecreate))
					}
				}
				return views, nil
			},
		},
		room: upgradeNoRoom,
		recreate: func(ctx context.Context, r spaceUpgradeRow) error {
			if r.box.Name != "web" {
				recreated = true
				return nil
			}
			local, remote := net.Pipe()
			done := make(chan struct{})
			go func() { defer close(done); server.ServeConn(ctx, remote, controller.Principal{}) }()
			err := controller.Call(ctx, local, hello, controller.Request{ID: rand.Text(), Method: "box.recreate", Space: "work", Args: []string{"web"}, Dash: -1}, controller.ClientIO{Out: io.Discard, Err: &shown})
			<-done
			return err
		},
		stop: func(context.Context, upgradeFinalStopTarget) (upgradeFinalStopResult, error) {
			return upgradeFinalStopResult{}, nil
		},
	})
	if !recreated || err == nil || !strings.Contains(err.Error(), "1 box action completed, 1 outstanding") {
		t.Errorf("the other box was recreated: %v, %v", recreated, err)
	}
	refusal := unavailable("web", code, "work")
	if !showsEachLine(shown.String(), refusal, 2) {
		t.Errorf("%q is not there twice:\n%s", refusal, &shown)
	}
}

// A workdir that an edit names is made, but not by its preview. One that the box
// already had is not.
func TestAnEditMakesOnlyAWorkdirThatItNames(t *testing.T) {
	f := sessionStepFixture(t, "opencode")
	fakeVMCommands(t)
	code := canonicalTempDir(t)
	saveSpaceForTest(t, "work", code)
	app, next := filepath.Join(code, "app"), filepath.Join(code, "new")
	f.cfg.Workdir = agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: app, Canonical: app}
	if err := f.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	f.inSync()
	before, err := strictyaml.Marshal(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	apply, _ := editFixture(t, before)
	for _, step := range []struct {
		what, old, new string
		preview        []bool
		made           bool
	}{
		{"another setting", "schema_version: 2", "schema_version: 2\nmodel: some/other", nil, false},
		{"a new workdir, in the preview", app, next, []bool{true}, false},
		{"a new workdir", app, next, nil, true},
	} {
		edited := strings.ReplaceAll(string(before), step.old, step.new)
		if err := apply(controller.Principal{}, []byte(edited), step.preview...); err != nil {
			t.Fatalf("%s: %v", step.what, err)
		}
		if _, err := os.Stat(next); (err == nil) != step.made {
			t.Errorf("%s, the new folder: %v", step.what, err)
		}
		if _, err := os.Stat(app); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s made the folder that the box had: %v", step.what, err)
		}
	}
	if saved, err := agentbox.Load("work", "coder"); err != nil || saved.Workdir.MountSource() != next {
		t.Errorf("saved %+v: %v", saved, err)
	}
}

// What a refusal offers for a folder that was moved on purpose works: the edit
// to another folder goes through while the old one is gone, and so does the next
// start.
func TestABoxWhoseFolderWasMovedGetsTheNewOne(t *testing.T) {
	f := sessionStepFixture(t, "opencode")
	fakeVMCommands(t)
	code := canonicalTempDir(t)
	saveSpaceForTest(t, "work", code)
	app, moved := filepath.Join(code, "app"), filepath.Join(code, "moved")
	if err := os.Mkdir(moved, 0o755); err != nil {
		t.Fatal(err)
	}
	previous := container.CheckFolderFn
	t.Cleanup(func() { container.CheckFolderFn = previous })
	container.CheckFolderFn = func(_ context.Context, _ *spaceconfig.Config, folder string, _ bool) error {
		if _, err := os.Stat(folder); err != nil {
			return &container.FolderError{Path: folder}
		}
		return nil
	}
	ask := func(ctx context.Context, c *container.Client, cfg *agentbox.Config) (func(bool) error, error) {
		asked := *cfg // the answer alone
		_, err := validateAgentboxRuntime(ctx, c, &asked, true)
		return nil, err
	}
	preflightManagedReconcile = ask
	f.cfg.Workdir = agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: app, Canonical: app}
	if err := f.cfg.Save(); err != nil {
		t.Fatal(err)
	}
	f.inSync()
	f.actual.WorkdirSource, f.actual.WorkdirDest = app, f.cfg.Workdir.ContainerPath()
	c := container.New("work")
	if _, err := ask(t.Context(), c, f.cfg); err == nil || !strings.Contains(err.Error(), movedOnPurpose("coder", "work")) {
		t.Fatalf("before the edit: %v", err)
	}
	saved, err := editBox(t, f.cfg, func(s string) string { return strings.ReplaceAll(s, app, moved) })
	if err != nil || saved.Workdir.MountSource() != moved || len(f.inner.calls) != 1 {
		t.Fatalf("edit: %v, saved %+v, container calls %v", err, saved.Workdir, f.inner.calls)
	}
	if _, err := ask(t.Context(), c, saved); err != nil {
		t.Errorf("the next start: %v", err)
	}
}

// An edit that takes a box into the team asks for its folders before any other
// edit does. The workdir that it names is made before that.
func TestAnEditIntoTheTeamMakesItsWorkdirFirst(t *testing.T) {
	const child = "YOLOCTL_TEST_TEAM_EDIT_WORKDIR"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAnEditIntoTheTeamMakesItsWorkdirFirst$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native fixture: %v\n%s", err, out)
		}
		return
	}
	store, inventory := nativeTeamAdmissionFixture(t)
	space, err := spaceconfig.Load(store.Space)
	if err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(space.DefaultWorkdir, "new")
	room, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	room.Schema = managedchat.LiveAccessRoomSchema
	room.Channels = room.ChannelCatalog()
	room.Channels[0].Members = nil
	room.Channels[0].AIRCID = "9a96836b-d47f-41b6-9d35-384be18ba450"
	writeLiveAccessFixture(t, store, room)
	server := &fakeChatControl{schema: managedchat.InviteAccessSchema, channelID: room.Channels[0].AIRCID, channelState: "active", features: append(slices.Clone(deleteFeatures), "invite-access", "control-invite-access")}
	if server.applied, err = store.Render(room); err != nil {
		t.Fatal(err)
	}
	control := server.serve(t, store)
	oldOpen := openChannelAccessControlFn
	t.Cleanup(func() { openChannelAccessControlFn = oldOpen })
	openChannelAccessControlFn = func(context.Context, string, *managedchat.Room, []boxstate.Box) (managedchat.Control, error) {
		return control, nil
	}
	oldStore, oldState, oldDoc, oldLock, oldBoxLock, oldCheck := nativeChatStoreFn, resolveBoxChangeState, controllerDocumentFn, lockControllerDocument, lockSessionBoxFn, container.CheckFolderFn
	t.Cleanup(func() {
		nativeChatStoreFn, resolveBoxChangeState, controllerDocumentFn, lockControllerDocument, lockSessionBoxFn, container.CheckFolderFn = oldStore, oldState, oldDoc, oldLock, oldBoxLock, oldCheck
	})
	nativeChatStoreFn = func() (managedchat.Store, error) { return store, nil }
	lockControllerDocument = func(_ context.Context, _ string, entity func() (func(), error)) (func(), error) { return entity() }
	lockSessionBoxFn = func(string, string) (*agentsession.BoxLock, error) { return &agentsession.BoxLock{}, nil }
	resolveBoxChangeState = func(context.Context, *agentbox.Config) (boxstate.Box, agentbox.ActualState, error) {
		return boxstate.Box{Runtime: boxstate.RuntimeMissing, DiffPlan: &agentbox.DiffPlan{NeedsCreate: true}}, agentbox.ActualState{}, nil
	}
	asked := false
	container.CheckFolderFn = func(_ context.Context, _ *spaceconfig.Config, folder string, _ bool) error {
		asked = asked || folder == next
		if _, err := os.Stat(folder); err != nil {
			return &container.FolderError{Path: folder}
		}
		return nil
	}
	gone := filepath.Join(space.DefaultWorkdir, "gone")
	cfg := &agentbox.Config{Name: "coder", ID: agentbox.NewIdentity(), Space: store.Space, Agent: "claude", Account: "fixture", Image: defaultAgentboxImage, Features: []string{"yolo.chat.skill"},
		Workdir: agentbox.Workdir{Mode: agentbox.WorkdirModeHost, Source: gone, Canonical: gone}}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	inventory.Declarations[cfg.Name] = cfg.ID
	before, err := os.ReadFile(cfg.Path())
	if err != nil {
		t.Fatal(err)
	}
	controllerDocumentFn = func(string, string, string) (editDocument, error) {
		return editDocument{Revision: "current", Data: before}, nil
	}
	features := []string{"yolo.chat.skill", "yolo.team"}
	payloadFor := func(t *testing.T, folder string) []byte {
		t.Helper()
		edited := *cfg
		edited.Features = features
		edited.Workdir.Source, edited.Workdir.Canonical = folder, folder
		raw, err := strictyaml.Marshal(&edited)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(editDocument{Revision: "current", Data: raw})
		if err != nil {
			t.Fatal(err)
		}
		return payload
	}
	t.Run("missing saved workdir before the first room question", func(t *testing.T) {
		empty, _ := roomRuntimeFixture(t)
		empty.Space, empty.DiskID = store.Space, store.DiskID
		saved := nativeChatStoreFn
		t.Cleanup(func() { nativeChatStoreFn = saved })
		nativeChatStoreFn = func() (managedchat.Store, error) { return empty, nil }

		ctx := context.WithValue(t.Context(), teamBoxPreviewKey{}, true)
		want := unavailable(cfg.Name, gone, cfg.Space)
		err := runSet(ctx, io.Discard, cfg.Space, cfg.Name, setOptions{Features: &features})
		if err == nil || !IsUserError(err) || err.Error() != want {
			t.Errorf("set preview = %v, want %q", err, want)
		}
		_, err = runControllerDocument(ctx, controller.Request{Method: "box.edit.apply", Space: cfg.Space, Args: []string{cfg.Name}, Payload: payloadFor(t, gone)}, "")
		if err == nil || !IsUserError(err) || err.Error() != want {
			t.Errorf("edit preview = %v, want %q", err, want)
		}
		if _, err := os.Lstat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("saved workdir after preview: %v", err)
		}
	})

	payload := payloadFor(t, next)
	stop := errors.New("the edit may begin")
	for _, preview := range []bool{true, false} {
		asked = false
		ctx := controller.WithEffectGate(t.Context(), func(context.Context, controller.EffectIntent) error { return stop })
		ctx = context.WithValue(ctx, teamBoxPreviewKey{}, preview)
		_, err := runControllerDocument(ctx, controller.Request{Method: "box.edit.apply", Space: cfg.Space, Args: []string{cfg.Name}, Payload: payload}, "")
		if preview && err != nil || !preview && !errors.Is(err, stop) || !asked {
			t.Errorf("preview %v: asked %v, %v", preview, asked, err)
		}
		if _, err := os.Stat(next); (err == nil) == preview {
			t.Errorf("preview %v, the new folder: %v", preview, err)
		}
	}
}
