package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestLimaChatReplacementChecksBrokenVMProcessExit(t *testing.T) {
	for _, tt := range []struct {
		name string
		live bool
	}{
		{name: "dead processes"},
		{name: "tracked live process", live: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := limaChatReplacementFixture(t, "Broken")
			if tt.live {
				pidFile := filepath.Join(home, "yolo-work", "ha.pid")
				if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			reachedDeletion := errors.New("fixture reached VM deletion")
			oldFind, oldDelete := spaceDestroyFindInstance, spaceDestroyDelete
			t.Cleanup(func() { spaceDestroyFindInstance, spaceDestroyDelete = oldFind, oldDelete })
			spaceDestroyFindInstance = func(context.Context, string) (vmhost.Instance, bool, error) {
				return vmhost.Instance{Status: "Broken", VMType: "qemu"}, true, nil
			}
			spaceDestroyDelete = func(_ context.Context, space string, force bool) error {
				if tt.live || space != "work" || !force {
					t.Fatalf("unsafe stale VM deletion: space %q, force %t, live %t", space, force, tt.live)
				}
				return reachedDeletion
			}

			_, err := executeSpaceLookupCLI(t, "space", "recreate", "work", "--force")
			if tt.live {
				if err == nil || !strings.Contains(err.Error(), "still alive or inaccessible") {
					t.Fatalf("teardown did not identify the tracked process: %v", err)
				}
			} else if !errors.Is(err, reachedDeletion) {
				t.Fatalf("broken VM did not reach stale metadata removal: %v", err)
			}
		})
	}
}

func TestLimaChatReplacementKeepsRunningVMOnShellFailure(t *testing.T) {
	home := limaChatReplacementFixture(t, "Running")
	t.Setenv("FAKE_LIMA_FAIL", "shell")
	_, err := executeSpaceLookupCLI(t, "space", "recreate", "work", "--force")
	for _, want := range []string{"Old VM retained", "exit status 23", "yoloctl space stop work", "yoloctl space recreate work"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("replacement error %v omits %q", err, want)
		}
	}
	status, err := os.ReadFile(filepath.Join(home, "yolo-work", "status"))
	if err != nil || string(status) != "Running" {
		t.Fatalf("old VM was changed after the failed check: status %q, err %v", status, err)
	}
}

func limaChatReplacementFixture(t *testing.T, status string) string {
	t.Helper()
	stubOperatorClient(t, nil)
	home := fakeLima(t)
	boot := saveSpaceLookupFixture(t, "work")
	if err := vmhost.New().CreateAccountDisk(t.Context(), boot.DiskID); err != nil {
		t.Fatal(err)
	}
	instance, err := vmhost.InstanceDir(boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(instance, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(instance, "status"), []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
	prepare := prepareChatMedia
	t.Cleanup(func() { prepareChatMedia = prepare })
	prepareChatMedia = func(context.Context) error { return nil }
	return home
}

func TestLimaChatRetirementRemedy(t *testing.T) {
	cause := errors.New("exit status 2")
	const replacement = "could not retire Lima chat before replacement. Old VM retained: exit status 2. To replace it, run `yoloctl space stop up-shares`, then `yoloctl space recreate up-shares`"
	for _, tt := range []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"recreate", t.Context(), replacement},
		{"upgrade", context.WithValue(t.Context(), spaceUpgradeKey{}, true),
			replacement + ". To finish the upgrade, then run `yoloctl space upgrade up-shares`."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := vmhost.ChatRetirementError("up-shares", cause, isSpaceUpgrade(tt.ctx))
			if got.Error() != tt.want || !errors.Is(got, cause) {
				t.Fatalf("got %q wrapping cause=%v, want %q wrapping the cause", got, errors.Is(got, cause), tt.want)
			}
		})
	}
}
