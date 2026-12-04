package rusthelperinputs

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/openshell"
)

func TestRustLinkedProducer(t *testing.T) {
	cargo := os.Getenv("YOLOCTL_RUST_TEST_CARGO")
	if cargo == "" {
		t.Skip("requires Cargo, the pinned Rust compiler and both musl targets")
	}
	identity, err := Current()
	if err != nil {
		t.Fatal(err)
	}
	compiler, err := exec.CommandContext(t.Context(), "rustc", "-V").Output()
	if err != nil {
		t.Fatal(err)
	}
	pins := openshell.RustHelperPins{Inputs: openshell.RustHelperInputs(identity), RustcVersion: strings.TrimSpace(string(compiler))}
	cache := t.TempDir()
	for _, platform := range []struct{ arch, target string }{{"amd64", "x86_64-unknown-linux-musl"}, {"arm64", "aarch64-unknown-linux-musl"}} {
		t.Run(platform.arch, func(t *testing.T) {
			build := func(profile string) *os.File {
				t.Helper()
				args := []string{"build", "--locked", "--bin", "yoloctl-openshell-helper", "--target", platform.target, "--config", "target." + platform.target + ".linker=\"rust-lld\""}
				if profile == "release" {
					args = append(args, "--release")
				}
				cmd := exec.CommandContext(t.Context(), cargo, args...)
				cmd.Env = append(os.Environ(), "CARGO_TARGET_DIR="+cache)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("compile helper: %v\n%s", err, out)
				}
				f, err := os.Open(filepath.Join(cache, platform.target, profile, "yoloctl-openshell-helper"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = f.Close() })
				return f
			}
			release := build("release")
			if err := openshell.CheckRustHelperProducer(release, pins, platform.arch); err != nil {
				t.Fatal(err)
			}
			if platform.arch == runtime.GOARCH {
				checkRustOrdinaryEntry(t, release.Name())
			}
			wrong := pins
			wrong.Inputs.DependenciesSHA256 = strings.Repeat("0", 64)
			if err := openshell.CheckRustHelperProducer(release, wrong, platform.arch); err == nil {
				t.Fatal("accepted mismatched dependency identity")
			}
			if platform.arch == "amd64" {
				if err := openshell.CheckRustHelperProducer(build("debug"), pins, platform.arch); err == nil {
					t.Fatal("accepted debug ELF as a release helper")
				}
			}
		})
	}
}

// The linked command reaches its real argv, identity, parent and qualification
// checks. A successful private or PID 1 launch requires the isolated runtime.
func checkRustOrdinaryEntry(t *testing.T, binary string) {
	t.Helper()
	l := openshell.HelperLaunch{Protocol: openshell.HelperProtocol, Workdir: "/workdir/project",
		Qualification: strings.Repeat("a", 64), HelperSHA256: strings.Repeat("b", 64), Incarnation: strings.Repeat("c", 32)}
	args, err := l.Args()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"missing-command", "unknown-role", "runtime", "supervisor", "boundary"} {
		t.Run(name, func(t *testing.T) {
			argv := append([]string(nil), args[1:]...)
			argv[1] = name
			if name == "missing-command" {
				argv = nil
			}
			err := exec.CommandContext(t.Context(), binary, argv...).Run()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatalf("ordinary entry result %v", err)
			}
		})
	}
}
