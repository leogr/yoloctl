package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/lima"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// A Lima VM that no command reaches gets a sentence that says what to do. What
// the guest itself answers keeps its meaning.
func TestSilentLimaVMNamesTheCommandsThatHelp(t *testing.T) {
	boot := imageUpdateFixture(t)
	boot.VM.Backend, boot.VM.Image = "lima", ""
	dir, err := lima.InstanceDir(boot.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lima.yaml"), lima.TemplateWithAccountDisk(nil, "", false), 0o600); err != nil {
		t.Fatal(err)
	}
	oldCommand, oldInstance := spaceOpenShellInitCommand, spaceOpenShellInstance
	t.Cleanup(func() { spaceOpenShellInitCommand, spaceOpenShellInstance = oldCommand, oldInstance })
	spaceOpenShellInstance = func(context.Context, string) (vmhost.Instance, bool, error) {
		return vmhost.Instance{Status: "Running"}, true, nil
	}
	silent := "The VM of space " + boot.Name + " doesn't answer. If it still doesn't in a minute, run yoloctl space stop " + boot.Name + " and then yoloctl space start " + boot.Name + "."
	// The upgrade's program can't start a space that is still on another build.
	upgrade := "The VM of space " + boot.Name + " doesn't answer. If it still doesn't in a minute and it's safe to stop all work in this space, run yoloctl space stop " + boot.Name + " && yoloctl space upgrade " + boot.Name
	for code, want := range map[int]string{0: "", 29: "exit status 29", 78: "made by an older yoloctl", 255: silent} {
		spaceOpenShellInitCommand = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
			return exec.CommandContext(ctx, "sh", "-c", "exit $1", "probe", strconv.Itoa(code))
		}
		err := checkSpaceOpenShellImage(t.Context(), boot)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) || code == 255 && err.Error() != want {
			t.Errorf("exit %d: %v, want %q", code, err, want)
		}
		if err := checkSpaceOpenShellImage(context.WithValue(t.Context(), spaceUpgradeKey{}, true), boot); code == 255 && (err == nil || err.Error() != upgrade) {
			t.Errorf("exit %d in an upgrade: %v, want %q", code, err, upgrade)
		}
	}
}
