package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
)

func TestBoxDestroyNeedsProofOfContainerAbsence(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("box destroy runs in the Linux controller")
	}
	for _, tc := range []struct {
		step, diagnostic   string
		keepManifest, gone bool
	}{
		{"inspect", "snapshot not found", false, false},
		{"inspect", "sudo: nerdctl: command not found", false, false},
		{"inspect", "1 errors: [no such object other]", true, false},
		{"inspect", "inspect c1: no such container", false, false},
		{"inspect", "permission denied", false, false},
		{"rm", "snapshot not found", false, false},
		{"inspect", "1 errors: [no such object c1]", false, true},
		{"prefix", "only a peer's ID matches", false, true},
		{"malformed", "unknown identity", false, false},
		{"mixed", "peer and unknown identity", false, false},
	} {
		t.Run(tc.step+"/"+tc.diagnostic, func(t *testing.T) {
			fakeLima(t)
			createTestSpace(t, "work")
			cfg := &agentbox.Config{Name: "c1", Space: "work", Agent: "none", Account: "none", Image: "img:1", Workdir: agentbox.NewEphemeralWorkdir()}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(cfg.Path())
			if err != nil {
				t.Fatal(err)
			}

			// Preparation sees a running non-native container. Fail the
			// second lookup inside Client.Remove or the subsequent rm.
			fallback, err := exec.LookPath("limactl")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			id := strings.Repeat("a", 64)
			t.Setenv("DESTROY_LIMA", fallback)
			t.Setenv("DESTROY_DIR", dir)
			t.Setenv("DESTROY_ID", id)
			t.Setenv("DESTROY_PEER_ID", "c10b"+strings.Repeat("0", 60))
			t.Setenv("DESTROY_STEP", tc.step)
			t.Setenv("DESTROY_DIAGNOSTIC", tc.diagnostic)
			const script = `#!/bin/sh
fail_once() {
    printf '%s' "$1" > "$DESTROY_DIR/step"
    printf '%s\n' "$DESTROY_DIAGNOSTIC" >&2
    exit 1
}
case "$*" in
    *"nerdctl ps "*)
        printf '{"ID":"%.12s","Names":"c1","Status":"Up 1 minute"}\n' "$DESTROY_ID" ;;
    *"nerdctl inspect --type container c1")
        if [ -f "$DESTROY_DIR/prepared" ] && [ ! -f "$DESTROY_DIR/step" ]; then
            case "$DESTROY_STEP" in
                inspect) fail_once inspect ;;
                prefix|malformed|mixed)
                    printf '%s' "$DESTROY_STEP" > "$DESTROY_DIR/step"
                    peer=$(printf '{"Id":"%s","Name":"peer","Config":{"Labels":{"nerdctl/name":"peer"}}}' "$DESTROY_PEER_ID")
                    case "$DESTROY_STEP" in
                        prefix) printf '[%s]\n' "$peer" ;;
                        malformed) printf '[{}]\n' ;;
                        mixed) printf '[%s,{}]\n' "$peer" ;;
                    esac
                    exit 0 ;;
            esac
        fi
        : > "$DESTROY_DIR/prepared"
        printf '[{"Id":"%s","Name":"/c1","State":{"Status":"running","Running":true}}]\n' "$DESTROY_ID" ;;
    *"nerdctl rm -f $DESTROY_ID") fail_once rm ;;
    *"nerdctl rm "*) fail_once unexpected-removal ;;
    *) exec "$DESTROY_LIMA" "$@" ;;
esac
`
			if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			old := destroyBoxData
			t.Cleanup(func() { destroyBoxData = old })
			removeDataCalled := false
			destroyBoxData = func(_ agentbox.LiveApplier, _ context.Context, space, name string) error {
				if space != cfg.Space || name != cfg.Name {
					t.Fatalf("unexpected target %s/%s", space, name)
				}
				removeDataCalled = true
				return nil
			}
			args := []string{cfg.Name, "--space", cfg.Space, "--force"}
			if tc.keepManifest {
				args = append(args, "--keep-manifest")
			}
			err = runSpaceCommand(t, newAgentboxDestroyCmd(), args...)
			if step, e := os.ReadFile(filepath.Join(dir, "step")); e != nil || string(step) != tc.step {
				t.Fatalf("reached %q, want %s: %v, %v", step, tc.step, err, e)
			}
			after, readErr := os.ReadFile(cfg.Path())
			if tc.gone {
				if err != nil || !removeDataCalled || !errors.Is(readErr, os.ErrNotExist) {
					t.Errorf("missing container should allow cleanup: destroy=%v, data removal=%t, read declaration=%v", err, removeDataCalled, readErr)
				}
				return
			}
			got, e := container.New(cfg.Space).Inspect(t.Context(), cfg.Name)
			if e != nil || got.ID != id || !got.Running {
				t.Fatalf("fixture lost running container: %v, %v", got, e)
			}
			if err == nil {
				t.Error("destroy reported success with the same container still running")
			} else if tc.step == "inspect" && !strings.Contains(err.Error(), tc.diagnostic) {
				t.Errorf("lost inspect error: %v", err)
			}
			if removeDataCalled {
				t.Error("destroy reached persistent data removal")
			}
			if readErr != nil || !bytes.Equal(before, after) {
				t.Errorf("declaration removed or changed with the same container still running: %v", readErr)
			}
		})
	}
}

// Damaged data folders refuse before the first effect of the destroy: the
// session holder, the container and the declaration stay.
func TestBoxDestroyChecksItsDataFoldersFirst(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("box destroy runs in the Linux controller")
	}
	fakeLima(t)
	createTestSpace(t, "work")
	cfg := &agentbox.Config{Name: "c1", Space: "work", Agent: "none", Account: "none", Image: "img:1", Workdir: agentbox.NewEphemeralWorkdir()}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	fallback, err := exec.LookPath("limactl")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("DESTROY_LIMA", fallback)
	t.Setenv("DESTROY_DIR", dir)
	const script = `#!/bin/sh
printf '%s\n' "$*" >> "$DESTROY_DIR/calls"
case "$*" in
    *"nerdctl ps "*) printf '{"ID":"aaaaaaaaaaaa","Names":"c1","Status":"Up 1 minute"}\n' ;;
    *) exec "$DESTROY_LIMA" "$@" ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	check, destroy := checkBoxDataRemoval, destroyBoxData
	t.Cleanup(func() { checkBoxDataRemoval, destroyBoxData = check, destroy })
	damage := errors.New("damaged data folder")
	var before []byte
	checkBoxDataRemoval = func(_ agentbox.LiveApplier, space, name string) error {
		if space != cfg.Space || name != cfg.Name {
			t.Errorf("unexpected target %s/%s", space, name)
		}
		before, _ = os.ReadFile(filepath.Join(dir, "calls"))
		return damage
	}
	destroyBoxData = func(agentbox.LiveApplier, context.Context, string, string) error {
		t.Error("the destroy went on to the data folders")
		return nil
	}
	if err := runSpaceCommand(t, newAgentboxDestroyCmd(), cfg.Name, "--space", cfg.Space, "--force"); !errors.Is(err, damage) {
		t.Errorf("destroy = %v", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("commands after the refusal: %q, %v", bytes.TrimPrefix(after, before), err)
	}
	for _, effect := range []string{" rm ", "systemctl", " stop "} {
		if bytes.Contains(before, []byte(effect)) {
			t.Errorf("%q ran before the check:\n%s", effect, before)
		}
	}
	if _, err := os.Stat(cfg.Path()); err != nil {
		t.Errorf("the declaration is gone: %v", err)
	}
}
