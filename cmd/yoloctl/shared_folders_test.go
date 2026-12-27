package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"

	"github.com/spf13/cobra"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

const wantPutBack = "Put the missing folders back, then run the command again."

// lostShares is a space of this build with three shares. The folders of code
// and code/lib are gone from the computer, the third is there.
type lostShares struct {
	*oldPlacesSpace
	code, lib string
}

func newLostShares(t *testing.T, backend, status string) *lostShares {
	t.Helper()
	s := oldLostShares(t, backend, status)
	s.thisBuild()
	return s
}

// oldLostShares is the same space as an older build left it.
func oldLostShares(t *testing.T, backend, status string) *lostShares {
	t.Helper()
	s := &lostShares{oldPlacesSpace: newOldPlacesSpace(t, backend, status)}
	s.code = filepath.Join(canonicalTempDir(t), "code")
	s.lib = filepath.Join(s.code, "lib")
	s.boot.Mounts = append(s.boot.Mounts, spaceconfig.Mount{Source: s.lib}, spaceconfig.Mount{Source: s.code, Writable: true})
	if err := s.boot.Save(); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *lostShares) thisBuild() {
	s.t.Helper()
	identity, err := controller.ExecutableIdentity()
	if err == nil {
		s.boot.Bundle = identity
		err = s.boot.Save()
	}
	mounts, placeErr := controllerMounts(s.boot)
	if err = errors.Join(err, placeErr); err == nil {
		err = newDeploymentVM().SetInstanceMounts(s.boot.Name, mounts)
	}
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *lostShares) list() string {
	return "Space fixture is missing these shared folders on this computer:\n  " + s.code + "\n  " + s.lib + "\n"
}

func (s *lostShares) question() string {
	return s.list() + "Create the missing folders empty? This won't restore your files. [y/N]: "
}

// asked counts the question and fails when anything else asks about folders.
func (s *lostShares) asked() int {
	s.t.Helper()
	n := strings.Count(s.screen, s.question())
	if all := strings.Count(s.screen, "Create the missing folders"); all != n {
		s.t.Errorf("asked in other words:\n%s", s.screen)
	}
	return n
}

func (s *lostShares) gone() bool {
	_, err := os.Lstat(s.code)
	return os.IsNotExist(err)
}

func noTerminal(t *testing.T) {
	t.Helper()
	spaceUpgradeVMInteractive = func(*cobra.Command) bool { return false } // the fixture restores it
}

// Only a yes makes the folders, and it's asked once for all of them.
func TestSpaceStartAsksBeforeItMakesSharedFolders(t *testing.T) {
	umask := fs.FileMode(syscall.Umask(0))
	syscall.Umask(int(umask))
	for backend, mode := range map[string]fs.FileMode{"lima": 0o750, "firecracker": 0o755} {
		for _, answer := range []string{"", "\n", "n\n", "y\n"} {
			t.Run(backend+"/"+strings.TrimSpace(answer), func(t *testing.T) {
				s := newLostShares(t, backend, "Stopped")
				if answer == "" {
					noTerminal(t)
				}
				err := s.run(answer, "start", "fixture")
				if answer != "y\n" {
					want, questions := wantPutBack, 1
					if answer == "" {
						want, questions = s.list()+wantPutBack, 0
					}
					if err == nil || errorText(err) != want || s.asked() != questions || len(s.events) != 0 || !s.gone() {
						t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
					}
					return
				}
				if err != nil || s.asked() != 1 || !slices.Contains(s.events, "boot with the new places") {
					t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
				}
				for _, folder := range []string{s.code, s.lib} {
					info, err := os.Lstat(folder)
					if err != nil || info.Mode() != fs.ModeDir|mode&^umask || strings.Count(s.logs.String(), "created "+folder+"\n") != 1 {
						t.Errorf("%s: %v, %v\n%s", folder, info, err, &s.logs)
					}
				}
			})
		}
	}
}

// Whatever starts a stopped space asks, and a no leaves it off.
func TestEveryStartAsksAboutSharedFolders(t *testing.T) {
	for _, args := range [][]string{
		{"start", "fixture", "--update-controller"},
		{"export", "fixture", "backup.tar.gz"},
		{"ssh", "fixture", "--start", "--", "true"},
		{"recreate", "fixture", "--force"},
	} {
		t.Run(args[0], func(t *testing.T) {
			s := newLostShares(t, "lima", "Stopped")
			t.Chdir(t.TempDir())
			if err := s.run("n\n", args...); err == nil || errorText(err) != wantPutBack || s.asked() != 1 || len(s.events) != 0 || !s.gone() {
				t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
			}
		})
	}
}

// A space that isn't restarted needs no folder.
func TestARunningSpaceIsNotAskedAboutSharedFolders(t *testing.T) {
	for _, args := range [][]string{{"start", "fixture"}, {"start", "fixture", "--update-controller"}, {"stop", "fixture"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			s := newLostShares(t, "lima", "Running")
			if err := s.run("", args...); err != nil || s.asked() != 0 || !s.gone() {
				t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
			}
		})
	}
}

// A share's own name must be a real folder. That's said before anything is made.
func TestSpaceStartRefusesASharedFolderThatIsNoFolder(t *testing.T) {
	for name, make := range map[string]func(string) error{
		"file":                func(p string) error { return os.WriteFile(p, nil, 0o600) },
		"symlink to a folder": func(p string) error { return os.Symlink(filepath.Dir(p), p) },
		"symlink to nowhere":  func(p string) error { return os.Symlink("nowhere", p) },
		"symlink to itself":   func(p string) error { return os.Symlink(filepath.Base(p), p) },
	} {
		for _, backend := range []string{"lima", "firecracker"} {
			t.Run(name+"/"+backend, func(t *testing.T) {
				s := newLostShares(t, backend, "Stopped")
				beside := filepath.Join(canonicalTempDir(t), "beside")
				s.boot.Mounts = append(s.boot.Mounts, spaceconfig.Mount{Source: beside})
				s.thisBuild()
				if err := make(beside); err != nil {
					t.Fatal(err)
				}
				want := "Space fixture needs " + beside + " to be a real folder on this computer. Put the folder back in its place, then run the command again."
				if err := s.run("y\n", "start", "fixture"); err == nil || errorText(err) != want || s.asked() != 0 || len(s.events) != 0 || !s.gone() {
					t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
				}
			})
		}
	}
	// The outer share is the one to put back, also when the inner one is saved first.
	for name, make := range map[string]func(string) error{
		"file":              func(p string) error { return os.WriteFile(p, nil, 0o600) },
		"symlink to itself": func(p string) error { return os.Symlink(filepath.Base(p), p) },
	} {
		t.Run(name+"/around another share", func(t *testing.T) {
			s := newLostShares(t, "lima", "Stopped")
			if err := make(s.code); err != nil {
				t.Fatal(err)
			}
			want := "Space fixture needs " + s.code + " to be a real folder on this computer. Put the folder back in its place, then run the command again."
			if err := s.run("y\n", "start", "fixture"); err == nil || errorText(err) != want || s.asked() != 0 || len(s.events) != 0 {
				t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
			}
		})
	}
	t.Run("below a file", func(t *testing.T) {
		s := newLostShares(t, "lima", "Stopped")
		s.boot.Mounts = slices.DeleteFunc(s.boot.Mounts, func(m spaceconfig.Mount) bool { return m.Source == s.code })
		s.thisBuild()
		if err := os.WriteFile(s.code, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := s.run("y\n", "start", "fixture"); err == nil || !strings.HasPrefix(errorText(err), "Space fixture needs "+s.lib+" to be a real folder") || len(s.events) != 0 {
			t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
		}
	})
	t.Run("a symlink above it is followed", func(t *testing.T) {
		s := newLostShares(t, "lima", "Stopped")
		real := canonicalTempDir(t)
		if err := os.MkdirAll(filepath.Join(real, "lib"), 0o700); err != nil {
			t.Fatal(err)
		}
		s.boot.Mounts = slices.DeleteFunc(s.boot.Mounts, func(m spaceconfig.Mount) bool { return m.Source == s.code })
		s.thisBuild()
		if err := os.Symlink(real, s.code); err != nil {
			t.Fatal(err)
		}
		if err := s.run("", "start", "fixture"); err != nil || s.asked() != 0 || !slices.Contains(s.events, "boot with the new places") {
			t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
		}
	})
}

// A folder that can't be made is named. What was made before it stays.
func TestAYesThatCannotMakeASharedFolder(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may write everywhere")
	}
	s := newLostShares(t, "lima", "Stopped")
	closed := canonicalTempDir(t)
	disk := filepath.Join(closed, "disk", "files")
	s.boot.Mounts = []spaceconfig.Mount{{Source: disk, Writable: true}, {Source: s.code, Writable: true}}
	s.thisBuild()
	if err := os.Chmod(closed, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) }) //nolint:gosec // the test's own folder
	want := "Could not create " + disk + ": permission denied. " + wantPutBack
	if s.code > disk {
		t.Fatalf("%s comes first", disk)
	}
	if err := s.run("y\n", "start", "fixture"); err == nil || errorText(err) != want || len(s.events) != 0 || s.gone() || !strings.Contains(s.logs.String(), "created "+s.code+"\n") {
		t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
	}
}

// A parent folder that is now a symlink into yoloctl's own storage makes a share
// look missing. Nothing is made there, and nobody is asked.
func TestAMissingSharedFolderIsNotMadeInYoloctlsOwnStorage(t *testing.T) {
	s := newLostShares(t, "lima", "Stopped")
	root, err := layout.ConfigRoot()
	if err == nil {
		s.boot.Mounts = slices.DeleteFunc(s.boot.Mounts, func(m spaceconfig.Mount) bool { return m.Source == s.code })
		s.thisBuild()
		err = os.Symlink(root, s.code)
	}
	if err != nil {
		t.Fatal(err)
	}
	err = s.run("y\n", "start", "fixture")
	if _, made := os.Lstat(filepath.Join(root, "lib")); err == nil || s.asked() != 0 || len(s.events) != 0 || !os.IsNotExist(made) {
		t.Fatalf("%v, %v\n%q\n%s", err, made, s.events, s.said())
	}
}

// folderEater takes the shares away when the VM is configured.
type folderEater struct {
	controllerDeploymentVM
	eat func()
}

func (v folderEater) SetInstanceMounts(space string, mounts []vmhost.Mount) error {
	v.eat()
	return v.controllerDeploymentVM.SetInstanceMounts(space, mounts)
}

// The boot only looks: without a new yes nothing is made there.
func TestABootMakesNoSharedFolder(t *testing.T) {
	for _, backend := range []string{"lima", "firecracker"} {
		t.Run(backend, func(t *testing.T) {
			s := newLostShares(t, backend, "Stopped")
			made := newDeploymentVM
			newDeploymentVM = func() controllerDeploymentVM {
				return folderEater{made(), func() {
					if err := os.RemoveAll(s.code); err != nil {
						t.Fatal(err)
					}
				}}
			}
			if err := s.run("y\ny\n", "start", "fixture"); err == nil || errorText(err) != s.list()+wantPutBack || s.asked() != 1 || len(s.events) != 0 || !s.gone() {
				t.Fatalf("%v\n%q\n%s", err, s.events, s.said())
			}
		})
	}
}

// An upgrade that makes the VM new asks about the folders before the first start
// or removal: a no leaves the space as it was.
func TestSpaceUpgradeAsksAboutSharedFoldersBeforeItChangesTheSpace(t *testing.T) {
	for _, backend := range []string{"lima", "firecracker"} {
		for status, looked := range map[string][]string{"Running": {"look at the chat"}, "Stopped": nil} {
			t.Run(backend+"/"+status, func(t *testing.T) {
				s := oldLostShares(t, backend, status)
				err := s.run("y\nn\n", "upgrade", "fixture")
				if err == nil || errorText(err) != wantPutBack || s.asked() != 1 || !slices.Equal(s.events, looked) || s.status != status || !s.gone() || !s.oldPlaces() || s.selected() != "old-controller" ||
					strings.Contains(s.said(), "Starting space") || strings.Index(s.screen, oldPlacesQuestion) > strings.Index(s.screen, s.question()) {
					t.Fatalf("a no: %v\n%q\n%s", err, s.events, s.said())
				}
				if err := s.run("y\ny\n", "upgrade", "fixture"); err != nil || s.asked() != 1 || !slices.Contains(s.events, "boot with the new places") || s.gone() || s.oldPlaces() {
					t.Fatalf("a yes: %v\n%q\n%s", err, s.events, s.said())
				}
			})
		}
	}
}

// The old VM goes only after the yes, and the new one's start asks no more.
func TestSpaceRecreateAsksAboutSharedFoldersBeforeItRemovesTheVM(t *testing.T) {
	s := newLostShares(t, "lima", "Running")
	media, find, remove := prepareLimaChatMedia, spaceDestroyFindInstance, spaceDestroyDelete
	t.Cleanup(func() { prepareLimaChatMedia, spaceDestroyFindInstance, spaceDestroyDelete = media, find, remove })
	prepareLimaChatMedia = func(context.Context) error { return nil }
	spaceDestroyFindInstance = lookupDeploymentVM
	var after func()
	spaceDestroyDelete = func(context.Context, string, bool) error {
		s.record("remove the VM")
		s.status = ""
		after()
		return nil
	}
	if err := s.run("n\n", "recreate", "fixture", "--force"); err == nil || errorText(err) != wantPutBack || s.asked() != 1 || len(s.events) != 0 || !s.gone() {
		t.Fatalf("a no: %v\n%q\n%s", err, s.events, s.said())
	}
	after = func() {
		if err := os.RemoveAll(s.code); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.run("y\ny\n", "recreate", "fixture", "--force"); err == nil || !strings.HasSuffix(errorText(err), s.list()+wantPutBack) || s.asked() != 1 ||
		!slices.Contains(s.events, "remove the VM") || slices.Contains(s.events, "boot with the new places") || !s.gone() {
		t.Fatalf("gone again after the VM: %v\n%q\n%s", err, s.events, s.said())
	}
}

// The question comes before an upgrade closes the space for its new VM. Once the
// old VM is gone there is no question, but a later command asks again.
func TestVMImageUpdateAsksAboutSharedFoldersBeforeItClosesTheSpace(t *testing.T) {
	s := newLostShares(t, "firecracker", "Running")
	target := filepath.Join(t.TempDir(), "new")
	interrupted := errors.New("interrupted")
	spaceUpgradeVMInteractive = func(*cobra.Command) bool { return true }
	update := func(answers string) error {
		s.events = nil
		var screen bytes.Buffer
		defer func() { s.screen = screen.String() }()
		cmd := &cobra.Command{}
		cmd.SetIn(iotest.OneByteReader(strings.NewReader(answers)))
		cmd.SetErr(&screen)
		cmd.SetContext(t.Context())
		return replaceSpaceImage(askAboutFolders(cmd), s.boot, "", false, "new", io.Discard, imageUpdateOps{
			resolve: func(context.Context, string, string) (string, error) { return target, nil },
			remove:  func(context.Context, string, io.Writer) error { s.record("remove the VM"); return os.RemoveAll(s.code) },
			start: func(ctx context.Context, boot *spaceconfig.Bootstrap, _ io.Writer) error {
				if err := checkSharedFolders(ctx, boot); err != nil {
					return err
				}
				return interrupted
			},
			save: (*spaceconfig.Bootstrap).Save,
		})
	}
	if err := update("n\n"); err == nil || errorText(err) != wantPutBack || s.asked() != 1 || len(s.events) != 0 || !s.gone() || s.boot.ImageUpdate != nil {
		t.Fatalf("a no: %v\n%q\n%s", err, s.events, s.said())
	}
	if err := update("y\ny\n"); !strings.HasSuffix(errorText(err), s.list()+wantPutBack) || s.asked() != 1 || !slices.Equal(s.events, []string{"remove the VM"}) || !s.gone() {
		t.Fatalf("gone again after the VM: %v\n%q\n%s", err, s.events, s.said())
	}
	if err := update("y\n"); !errors.Is(err, interrupted) || s.asked() != 1 || len(s.events) != 0 || s.gone() {
		t.Fatalf("the retry: %v\n%q\n%s", err, s.events, s.said())
	}
}

// A changed list of shares asks about the shares that stay. The folder that is
// added is made without a question, and the one that is removed isn't needed.
func TestSpaceMountAsksAboutTheSharedFoldersThatStay(t *testing.T) {
	added := filepath.Join(canonicalTempDir(t), "added")
	for _, tc := range []struct {
		name     string
		args     []string
		mounts   func(*lostShares) []spaceconfig.Mount
		question bool
	}{
		{name: "add", args: []string{"add", added}, question: true},
		{name: "add, all others there", args: []string{"add", added}, mounts: func(s *lostShares) []spaceconfig.Mount { return s.boot.Mounts[:1] }},
		{name: "remove another", args: []string{"remove", ""}, question: true},
		{name: "remove the missing one", args: []string{"remove", "code"}, mounts: func(s *lostShares) []spaceconfig.Mount {
			return slices.DeleteFunc(slices.Clone(s.boot.Mounts), func(m spaceconfig.Mount) bool { return m.Source == s.lib })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newLostShares(t, "lima", "Running")
			path := tc.args[1]
			switch path {
			case "":
				path = s.boot.Mounts[0].Source
			case "code":
				path = s.code
			}
			settings := spaceconfig.Config{Name: "fixture", DefaultAccount: "personal", DefaultWorkdir: s.boot.Mounts[0].Source, AccountDiskID: s.boot.DiskID}
			if tc.args[0] == "remove" && path == settings.DefaultWorkdir {
				settings.DefaultWorkdir = s.code
			}
			if tc.mounts != nil {
				s.boot.Mounts = tc.mounts(s)
				s.thisBuild()
			}
			callControllerView = func(_ context.Context, _ *spaceconfig.Bootstrap, req controller.Request, streams controller.ClientIO) error {
				if req.Method == "space.settings" {
					return json.NewEncoder(streams.Out).Encode(settings)
				}
				s.record(req.Method)
				return nil
			}
			questions := 0
			if tc.question {
				questions = 1
				if err := s.run("n\n", "mount", tc.args[0], "fixture", path, "--yes"); err == nil || errorText(err) != wantPutBack || s.asked() != 1 || !s.gone() {
					t.Fatalf("a no: %v\n%q\n%s", err, s.events, s.said())
				}
			}
			// The fake bridge exits without a controller. The drain request
			// is unsent whether the hello write fails or the reply never comes.
			var unsent *controller.BeforeRequestError
			if err := s.run("y\n", "mount", tc.args[0], "fixture", path, "--yes"); !errors.As(err, &unsent) ||
				!slices.Equal(s.events, []string{"space.validate-grants"}) || s.asked() != questions || s.gone() == tc.question {
				t.Fatalf("a yes: %v\n%q\n%s", err, s.events, s.said())
			}
			if _, err := os.Lstat(added); !os.IsNotExist(err) {
				t.Fatalf("made before the drain: %v", err)
			}
		})
	}
}
