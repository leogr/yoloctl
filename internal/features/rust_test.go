package features

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/leogr/yoloctl/internal/capabilities"
)

// The approved catalog words, grant and the four retained directories.
func TestRustFeatureCatalogEntry(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f, err := Lookup("rust")
	if err != nil {
		t.Fatal(err)
	}
	if f.Description != "Rust through rustup. Cargo and rustc use the project’s toolchain and download it on first use." {
		t.Errorf("description = %q", f.Description)
	}
	if !slices.Equal(f.RequiresCapabilities, []string{"network.rust"}) {
		t.Errorf("capabilities = %v", f.RequiresCapabilities)
	}
	if !slices.Equal(f.CacheDirectories, []string{"cargo/bin", "cargo/git", "cargo/registry", "rustup"}) {
		t.Errorf("cache directories = %v", f.CacheDirectories)
	}
	if !IsBuiltin("rust") || !slices.Contains(BuiltinNames(), "rust") {
		t.Error("rust is not a built-in feature")
	}
	c, err := capabilities.Lookup("network.rust")
	if err != nil {
		t.Fatal(err)
	}
	if c.Description != "Allow rustup to download toolchains from static.rust-lang.org and allow rustup-managed cargo and rustc to reach crates.io." {
		t.Errorf("capability description = %q", c.Description)
	}
	// The grant names the programs the image's layout resolves to.
	want := [][]string{{rustCacheBin + "/rustup"}, {rustupHome + "/toolchains/*/bin/cargo", rustupHome + "/toolchains/*/bin/rustc"}}
	if len(c.Network) != len(want) {
		t.Fatalf("network grants = %+v", c.Network)
	}
	for i, g := range c.Network {
		if !slices.Equal(g.Binaries, want[i]) {
			t.Errorf("grant %s binaries = %v, want %v", g.PolicyName, g.Binaries, want[i])
		}
	}
}

func TestRustFeatureCacheDirectoriesWithAndWithoutCargo(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, names := range [][]string{{"rust"}, {"rust", "cargo"}, {"cargo", "rust"}, {"go", "rust", "rust"}} {
		dirs, err := RequiredCacheDirectories(names)
		if err != nil || strings.Join(dirs, ",") != "cargo/bin,cargo/git,cargo/registry,rustup" {
			t.Errorf("%v: %v %v", names, dirs, err)
		}
	}
}

// The recipe checks rustup-init's digest before running it, installs no
// toolchain and lays out the retained paths, in this order.
func TestRustInstallChecksRustupInitBeforeRunningIt(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	docker := render(t, "rust")
	steps := []string{
		`amd64) rust_target=x86_64-unknown-linux-gnu ;;`,
		`arm64) rust_target=aarch64-unknown-linux-gnu ;;`,
		`curl -fsSL --proto '=https' --tlsv1.2 -o "$rust_tmp/rustup-init" "https://static.rust-lang.org/rustup/dist/${rust_target}/rustup-init"`,
		`curl -fsSL --proto '=https' --tlsv1.2 -o "$rust_tmp/rustup-init.sha256" "https://static.rust-lang.org/rustup/dist/${rust_target}/rustup-init.sha256"`,
		`| sha256sum -c --quiet -`,
		`CARGO_HOME="$rust_tmp/cargo" RUSTUP_HOME="$rust_tmp/rustup" "$rust_tmp/rustup-init" -y --no-modify-path --default-toolchain none`,
		`mv "$rust_tmp/cargo/bin" ` + rustImageBin,
		`ln -sf /usr/local/lib/yoloctl/rust/launcher "/usr/local/bin/${rust_name##*/}"`,
		`printf '%s\n' 'default_toolchain = "stable"' > /etc/rustup/settings.toml`,
		"ln -sT " + rustCacheBin + " /home/sandbox/.cargo/bin",
		"ln -sT " + rustupHome + " /home/sandbox/.rustup",
		"ENV RUSTUP_HOME=" + rustupHome + "\n",
		"ENV PATH=$PATH:/home/sandbox/.cargo/bin\n",
	}
	at := 0
	for _, step := range steps {
		i := strings.Index(docker[at:], step)
		if i < 0 {
			t.Fatalf("missing or out of order: %s\n%s", step, docker)
		}
		at += i + len(step)
	}
	// Cargo configuration, credentials and install records stay in the layer.
	for _, bad := range []string{"RUSTUP_TOOLCHAIN", "1.99", "CARGO_HOME=/", "ENV CARGO_HOME", "--default-toolchain stable", "/workdir", "credentials", ".cargo/config", ".crates"} {
		if strings.Contains(docker, bad) {
			t.Errorf("rust recipe contains %q", bad)
		}
	}
	launcher := regexp.MustCompile(`printf '%s' '([A-Za-z0-9+/=]+)' \| base64 -d > /usr/local/lib/yoloctl/rust/launcher`).FindStringSubmatch(docker)
	if launcher == nil {
		t.Fatalf("launcher not installed:\n%s", docker)
	}
	if decoded, err := base64.StdEncoding.DecodeString(launcher[1]); err != nil || string(decoded) != rustLauncherScript {
		t.Fatalf("installed launcher differs from rust-launcher.sh: %v", err)
	}
	for _, line := range []string{"image=" + rustImageBin + "\n", "bin=" + rustCacheBin + "\n", `: "${RUSTUP_HOME:=` + rustupHome + `}"` + "\n"} {
		if !strings.Contains(rustLauncherScript, line) {
			t.Errorf("launcher lacks %q", line)
		}
	}
}

// The cargo feature's bytes are unchanged; with both features the shared
// git/registry links are emitted once, by cargo, in either order.
func TestRustAndCargoShareTheCargoCacheLinksOnce(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cargo, err := Lookup("cargo")
	if err != nil {
		t.Fatal(err)
	}
	const before = `RUN install -d -m 0700 -o sandbox -g sandbox /home/sandbox/.cargo /home/sandbox/.cache/cargo/git /home/sandbox/.cache/cargo/registry \
    && ln -sT /home/sandbox/.cache/cargo/git /home/sandbox/.cargo/git \
    && ln -sT /home/sandbox/.cache/cargo/registry /home/sandbox/.cargo/registry \
    && chown -h sandbox:sandbox /home/sandbox/.cargo/git /home/sandbox/.cargo/registry`
	if cargo.Install.Dockerfile != aptInstallDockerfile("cargo rustc")+before {
		t.Fatalf("cargo recipe changed:\n%s", cargo.Install.Dockerfile)
	}
	alone := render(t, "rust")
	if strings.Count(alone, before) != 1 {
		t.Fatalf("rust alone lacks the Cargo cache links:\n%s", alone)
	}
	for _, names := range [][]string{{"rust", "cargo"}, {"cargo", "rust"}} {
		docker := render(t, names...)
		if strings.Count(docker, "ln -sT /home/sandbox/.cache/cargo/git ") != 1 || strings.Count(docker, before) != 1 {
			t.Errorf("%v: Cargo cache links not emitted exactly once:\n%s", names, docker)
		}
		cargoAt := strings.Index(docker, "# Feature: cargo")
		if links := strings.Index(docker, before); links < cargoAt {
			t.Errorf("%v: the shared links are not cargo's", names)
		}
		for _, want := range []string{"--no-install-recommends cargo rustc", "rustup-init", "ln -sT " + rustCacheBin + " /home/sandbox/.cargo/bin"} {
			if !strings.Contains(docker, want) {
				t.Errorf("%v: missing %q", names, want)
			}
		}
	}
	// Catalog views show rust's own rendering.
	rust, _ := Lookup("rust")
	if strings.Count(rust.Install.Dockerfile, before) != 1 {
		t.Error("catalog rendering lacks the shared links")
	}
}

// The manual image build (GenerateDockerfile) renders the same recipe as the
// automatic composed image (InstallPlan) for rust alone and with cargo.
func TestRustManualAndAutomaticBuildsRenderTheSameRecipe(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, names := range [][]string{{"rust"}, {"rust", "cargo"}, {"cargo", "rust"}} {
		manual, err := GenerateDockerfile("base", names)
		if err != nil {
			t.Fatal(names, err)
		}
		if automatic := render(t, names...); manual != automatic {
			t.Errorf("%v: manual and automatic recipes differ:\nmanual:\n%s\nautomatic:\n%s", names, manual, automatic)
		}
		if strings.Count(manual, "ln -sT /home/sandbox/.cache/cargo/git ") != 1 || !strings.Contains(manual, "rustup-init") {
			t.Errorf("%v: manual recipe lacks the rust install or the single Cargo links:\n%s", names, manual)
		}
	}
}

// Appending the Cargo bin keeps the agent's managed folder first.
func TestRustPathKeepsAgentNpmPrecedence(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	out := render(t, "codex", "rust", AgentNpmRuntime("@openai/codex"))
	if rust := strings.Index(out, "ENV PATH=$PATH:/home/sandbox/.cargo/bin"); rust < 0 || rust > strings.LastIndex(out, agentPathLine) || !strings.HasSuffix(out, agentPathLine+"\n") {
		t.Fatalf("agent folder is not first on the final PATH:\n%s", out)
	}
}

// rustLauncherFixture installs the launcher against temporary image and
// cache folders, under the given names, with a manager that reports how it
// was run. Stub id programs select the box user or root, whatever UID runs
// the tests.
type rustLauncherFixture struct {
	image, bin, links, home, user, root string
}

// canonicalTempDir is a test directory without symlinks in its path: the
// child shell reports the physical working directory (macOS /var is a link).
func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func newRustLauncherFixture(t *testing.T, names ...string) rustLauncherFixture {
	t.Helper()
	root := canonicalTempDir(t)
	f := rustLauncherFixture{image: filepath.Join(root, "image"), bin: filepath.Join(root, "cache/cargo/bin"), links: filepath.Join(root, "local-bin"), home: filepath.Join(root, "cache/rustup"), user: filepath.Join(root, "user"), root: filepath.Join(root, "root")}
	for _, dir := range []string{f.image, f.links, f.user, f.root} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for dir, uid := range map[string]string{f.user: "2000", f.root: "0"} {
		if err := os.WriteFile(filepath.Join(dir, "id"), []byte("#!/bin/sh\necho "+uid+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := strings.NewReplacer(
		"image="+rustImageBin+"\n", "image="+f.image+"\n",
		"bin="+rustCacheBin+"\n", "bin="+f.bin+"\n",
		`: "${RUSTUP_HOME:=`+rustupHome+`}"`, `: "${RUSTUP_HOME:=`+f.home+`}"`,
	).Replace(rustLauncherScript)
	launcher := filepath.Join(root, "launcher")
	if err := os.WriteFile(launcher, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	manager := "#!/bin/sh\nprintf 'manager=%s name=%s args=%s cwd=%s home=%s\\n' image \"${0##*/}\" \"$*\" \"$PWD\" \"$RUSTUP_HOME\"\nexit \"${EXIT_WITH:-0}\"\n"
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(f.image, name), []byte(manager), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(launcher, filepath.Join(f.links, name)); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f rustLauncherFixture) run(t *testing.T, env []string, dir, name string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(filepath.Join(f.links, name), args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return string(out), code
}

// env is a bare non-login environment for the box user, or for root.
func (f rustLauncherFixture) env(root bool, extra ...string) []string {
	id := f.user
	if root {
		id = f.root
	}
	return append([]string{"PATH=" + id + ":/usr/bin:/bin", "HOME=" + os.TempDir()}, extra...)
}

func TestRustLauncherPublishesRustupOnceAndKeepsRetainedEntries(t *testing.T) {
	names := []string{"cargo", "rustc", "rustup", "rustfmt"}
	f := newRustLauncherFixture(t, names...)
	if err := os.MkdirAll(f.bin, 0o700); err != nil {
		t.Fatal(err)
	}
	work := canonicalTempDir(t)
	// An empty mounted cache: a bare non-login environment, argv and cwd.
	out, code := f.run(t, f.env(false, "EXIT_WITH=3"), work, "cargo", "build", "--locked")
	if code != 3 || out != "manager=image name=cargo args=build --locked cwd="+work+" home="+f.home+"\n" {
		t.Fatalf("cold cargo: code %d output %q", code, out)
	}
	image, _ := os.ReadFile(filepath.Join(f.image, "rustup"))
	info, err := os.Lstat(filepath.Join(f.bin, "rustup"))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o755 {
		t.Fatalf("published rustup: %v %v", info, err)
	}
	if got, _ := os.ReadFile(filepath.Join(f.bin, "rustup")); string(got) != string(image) {
		t.Fatal("published rustup differs from the image copy")
	}
	entries, _ := os.ReadDir(f.bin)
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, []string{"cargo", "rustc", "rustfmt", "rustup"}) {
		t.Fatalf("cache bin entries = %v (no temporary files expected)", got)
	}
	for _, proxy := range []string{"cargo", "rustc", "rustfmt"} {
		if target, err := os.Readlink(filepath.Join(f.bin, proxy)); err != nil || target != "rustup" {
			t.Fatalf("%s proxy = %q %v", proxy, target, err)
		}
	}
	// An explicit RUSTUP_HOME is kept.
	out, _ = f.run(t, f.env(false, "RUSTUP_HOME=/elsewhere"), work, "rustc", "--version")
	if out != "manager=image name=rustc args=--version cwd="+work+" home=/elsewhere\n" {
		t.Fatalf("warm rustc: %q", out)
	}

	// Retained entries win: a box-updated rustup and a replaced proxy stay,
	// and only a missing proxy is linked again.
	retained := "#!/bin/sh\nprintf 'manager=retained name=%s\\n' \"${0##*/}\"\n"
	if err := os.Remove(filepath.Join(f.bin, "rustup")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.bin, "rustup"), []byte(retained), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(f.bin, "rustfmt")); err != nil {
		t.Fatal(err)
	}
	out, code = f.run(t, f.env(false), work, "rustfmt")
	if code != 0 || out != "manager=retained name=rustfmt\n" {
		t.Fatalf("retained rustup not used: %d %q", code, out)
	}
	if got, _ := os.ReadFile(filepath.Join(f.bin, "rustup")); string(got) != retained {
		t.Fatal("retained rustup replaced")
	}

	// An explicit clear empties the cache; the next call starts cold again,
	// and a missing directory is recreated private to the box user.
	if err := os.RemoveAll(filepath.Dir(f.bin)); err != nil {
		t.Fatal(err)
	}
	out, code = f.run(t, f.env(false), work, "rustup", "show")
	if code != 0 || out != "manager=image name=rustup args=show cwd="+work+" home="+f.home+"\n" {
		t.Fatalf("after clear: %d %q", code, out)
	}
	for _, dir := range []string{f.bin, filepath.Dir(f.bin)} {
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("%s: %v %v", dir, info, err)
		}
	}
}

func TestRustLauncherRefusesOtherNamesAndRootUsesTheImage(t *testing.T) {
	f := newRustLauncherFixture(t, "cargo", "rustup")
	if err := os.Symlink(filepath.Join(filepath.Dir(f.links), "launcher"), filepath.Join(f.links, "curl")); err != nil {
		t.Fatal(err)
	}
	out, code := f.run(t, f.env(false), canonicalTempDir(t), "curl", "https://example.com")
	if code != 127 || !strings.Contains(out, "curl is not a rustup command") {
		t.Fatalf("unknown name: %d %q", code, out)
	}
	// A root image build step runs the image copy and writes no cache.
	work := canonicalTempDir(t)
	out, code = f.run(t, f.env(true), work, "cargo", "fetch")
	if code != 0 || out != "manager=image name=cargo args=fetch cwd="+work+" home="+f.home+"\n" {
		t.Fatalf("root: %d %q", code, out)
	}
	if _, err := os.Lstat(f.bin); !os.IsNotExist(err) {
		t.Fatal("root wrote the box cache", err)
	}
}

// Concurrent first calls each run a complete rustup.
func TestRustLauncherConcurrentFirstCalls(t *testing.T) {
	f := newRustLauncherFixture(t, "cargo", "rustc", "rustup")
	if err := os.MkdirAll(f.bin, 0o700); err != nil {
		t.Fatal(err)
	}
	work := canonicalTempDir(t)
	var wg sync.WaitGroup
	outs := make([]string, 8)
	codes := make([]int, 8)
	for i := range outs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(filepath.Join(f.links, []string{"cargo", "rustc"}[i%2]))
			cmd.Dir, cmd.Env = work, f.env(false)
			out, err := cmd.CombinedOutput()
			outs[i] = string(out)
			if err != nil {
				codes[i] = 1
			}
		}()
	}
	wg.Wait()
	for i, out := range outs {
		if codes[i] != 0 || !strings.HasPrefix(out, "manager=image name="+[]string{"cargo", "rustc"}[i%2]+" ") {
			t.Errorf("call %d: %d %q", i, codes[i], out)
		}
	}
	entries, _ := os.ReadDir(f.bin)
	if len(entries) != 3 {
		t.Fatalf("cache bin entries: %v", entries)
	}
}
