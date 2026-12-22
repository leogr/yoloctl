package agentnpm

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func needTools(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			t.Skip(err)
		}
	}
}

// install is InstallCommand against folders of the test. No other process
// counts as User's unless the test puts it in proc.
type install struct{ prefix, home, proc string }

func newInstall(t *testing.T) install {
	t.Helper()
	root := t.TempDir()
	i := install{filepath.Join(root, "npm"), filepath.Join(root, "home"), filepath.Join(root, "proc")}
	for _, dir := range []string{i.prefix, i.home, i.proc} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return i
}

func (i install) command(t *testing.T, pkg string, env ...string) *exec.Cmd {
	argv := installCommand(i.prefix, filepath.Join(i.home, ".npm"), i.proc, pkg)
	cmd := exec.CommandContext(t.Context(), argv[0], argv[1:]...)
	cmd.Dir = i.home
	cmd.Env = append(append(os.Environ(), "HOME="+i.home, "TMPDIR="+i.home), env...)
	return cmd
}

// fakeNpm puts body on PATH as npm.
func fakeNpm(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "npm"), []byte("#!/bin/sh\n"+body), 0o700); err != nil {
		t.Fatal(err)
	}
	return "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

func folderWith(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

// A registry whose latest release of @vendor/agent the test chooses. It can
// keep a package file back: npm asks for it after it has moved the installed
// version aside.
func TestInstallAfterAKilledNpm(t *testing.T) {
	needTools(t, "npm", "node", "flock")
	pack := func(version string) []byte {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		w := tar.NewWriter(z)
		body := fmt.Sprintf(`{"name":"@vendor/agent","version":%q}`, version)
		if err := w.WriteHeader(&tar.Header{Name: "package/package.json", Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
		_, _ = w.Close(), z.Close()
		return b.Bytes()
	}
	latest, asked, hold := "1.0.0", make(chan struct{}, 9), false
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version, tarball := strings.CutPrefix(r.URL.Path, "/files/")
		switch {
		case tarball && hold:
			asked <- struct{}{}
			<-r.Context().Done()
		case tarball:
			_, _ = w.Write(pack(version))
		case r.URL.Path == "/@vendor/agent":
			sum := sha512.Sum512(pack(latest))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "@vendor/agent", "dist-tags": map[string]string{"latest": latest},
				"versions": map[string]any{latest: map[string]any{"name": "@vendor/agent", "version": latest,
					"dist": map[string]string{"tarball": server.URL + "/files/" + latest, "integrity": "sha512-" + base64.StdEncoding.EncodeToString(sum[:])}}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	i := newInstall(t)
	npm := func() *exec.Cmd {
		return i.command(t, "@vendor/agent", "npm_config_registry="+server.URL, "npm_config_audit=false", "npm_config_update_notifier=false")
	}
	if out, err := npm().CombinedOutput(); err != nil {
		t.Fatalf("first install: %v\n%s", err, out)
	}

	latest, hold = "2.0.0", true
	cut := npm()
	cut.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cut.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cut.Wait() }()
	select {
	case <-asked:
	case err := <-ended:
		t.Fatalf("npm ended before it asked for the package file: %v", err)
	}
	_ = syscall.Kill(-cut.Process.Pid, syscall.SIGKILL) // npm too, not only its shell
	<-ended
	if err := exec.CommandContext(t.Context(), "flock", i.home, "true").Run(); err != nil { // until npm is gone
		t.Fatal(err)
	}
	hold = false
	retired := retiredFolder(packageFolder(i.prefix, "@vendor/agent"))
	if !exists(retired) {
		t.Fatalf("npm no longer moves the installed version to %s", retired)
	}

	if out, err := npm().CombinedOutput(); err != nil {
		t.Fatalf("install after the cut: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(packageFolder(i.prefix, "@vendor/agent"), "package.json"))
	if err != nil || !strings.Contains(string(raw), "2.0.0") || exists(retired) {
		t.Fatalf("installed %s (%v), leftover %v", raw, err, exists(retired))
	}
}

// Only npm's own leftover of this package goes, and only while the package
// itself is there.
func TestInstallRemovesOnlyTheRetiredFolder(t *testing.T) {
	needTools(t, "flock")
	for _, pkg := range []string{"agent", "@vendor/agent", "a*(b)'c"} {
		for _, tc := range []struct {
			name         string
			noPackage    bool
			linkPackage  bool
			linkRetired  bool
			otherProcess bool
			gone, busy   bool
		}{
			{name: "both", gone: true},
			{name: "only-copy", noPackage: true},
			{name: "package-is-a-link", linkPackage: true},
			{name: "retired-is-a-link", linkRetired: true},
			{name: "older-npm-running", otherProcess: true, busy: true},
			{name: "older-npm-only-copy", noPackage: true, otherProcess: true, busy: true},
		} {
			t.Run(strings.ReplaceAll(pkg, "/", "_")+"/"+tc.name, func(t *testing.T) {
				i := newInstall(t)
				folder := packageFolder(i.prefix, pkg)
				retired, elsewhere := retiredFolder(folder), filepath.Join(i.home, "elsewhere")
				lookalike := retired[:len(retired)-1] + "_"
				folderWith(t, elsewhere)
				folderWith(t, lookalike)
				place := func(path string, link bool) {
					if !link {
						folderWith(t, path)
					} else if err := os.Symlink(elsewhere, path); err != nil {
						t.Fatal(err)
					}
				}
				if !tc.noPackage {
					place(folder, tc.linkPackage)
				}
				place(retired, tc.linkRetired)
				if tc.otherProcess {
					folderWith(t, filepath.Join(i.proc, "4242"))
				}
				ran := filepath.Join(i.home, "ran")
				err := i.command(t, pkg, fakeNpm(t, `for a; do :; done; printf %s "$a" > "$HOME/ran"`)).Run()
				var exit *exec.ExitError
				if busy := errors.As(err, &exit) && exit.ExitCode() == Busy; busy != tc.busy || !busy && err != nil {
					t.Fatalf("busy %v: %v", busy, err)
				}
				if got, _ := os.ReadFile(ran); tc.busy == (string(got) == pkg+"@latest") {
					t.Fatalf("npm got %q", got)
				}
				if exists(retired) == tc.gone || !exists(lookalike) || !exists(filepath.Join(elsewhere, "package.json")) || exists(folder) == tc.noPackage {
					t.Fatalf("package %v, retired %v, lookalike %v, link target %v", exists(folder), exists(retired), exists(lookalike), exists(filepath.Join(elsewhere, "package.json")))
				}
			})
		}
	}
}

// npm holds the lock itself, so a second install neither starts npm nor
// touches a folder until the first npm has ended.
func TestInstallRefusesWhileAnotherRuns(t *testing.T) {
	needTools(t, "flock")
	i := newInstall(t)
	folder := packageFolder(i.prefix, "agent")
	folderWith(t, retiredFolder(folder)) // the first npm has moved the package here
	path := fakeNpm(t, "echo started\nread end\n")
	first := i.command(t, "agent", path)
	in, err := first.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := first.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Read(make([]byte, 8)); err != nil {
		t.Fatal(err)
	}
	ran := filepath.Join(i.home, "ran")
	second := fakeNpm(t, `: > "$HOME/ran"`)
	for _, vacant := range []bool{true, false} {
		if !vacant {
			folderWith(t, folder)
		}
		err := i.command(t, "agent", second).Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != Busy || exists(ran) || !exists(retiredFolder(folder)) {
			t.Fatalf("vacant %v: %v, npm ran %v, retired folder %v", vacant, err, exists(ran), exists(retiredFolder(folder)))
		}
	}
	_ = in.Close()
	_ = first.Wait()
	if err := i.command(t, "agent", second).Run(); err != nil || !exists(ran) || exists(retiredFolder(folder)) {
		t.Fatalf("after the first ended: %v, npm ran %v, retired folder %v", err, exists(ran), exists(retiredFolder(folder)))
	}
}

// A package script can end npm with any status, Busy included. Only the
// script's own refusal may say that another install is running.
func TestInstallKeepsBusyForItsOwnRefusal(t *testing.T) {
	for npm, want := range map[int]int{Busy: 1, 1: 1, 7: 7} {
		i := newInstall(t)
		err := i.command(t, "agent", fakeNpm(t, fmt.Sprintf("exit %d", npm))).Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != want {
			t.Errorf("npm ended with %d: %v, want %d", npm, err, want)
		}
	}
}

// Without flock npm runs as it always did, and nothing is removed.
func TestInstallWithoutFlock(t *testing.T) {
	i := newInstall(t)
	folder := packageFolder(i.prefix, "agent")
	folderWith(t, folder)
	folderWith(t, retiredFolder(folder))
	path := fakeNpm(t, `: > "$HOME/ran"`)
	only, _, _ := strings.Cut(path, string(os.PathListSeparator))
	cmd := i.command(t, "agent", only)
	if err := cmd.Run(); err != nil || !exists(filepath.Join(i.home, "ran")) || !exists(retiredFolder(folder)) {
		t.Fatalf("%v, npm ran %v, retired folder %v", err, exists(filepath.Join(i.home, "ran")), exists(retiredFolder(folder)))
	}
}
