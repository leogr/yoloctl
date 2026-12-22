package spacearchive

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"gopkg.in/yaml.v3"
)

// `account destroy` may remove the default account, and with --force one that
// a box selects. A backup keeps exactly that state: the names stay, the
// account stays absent.
func TestArchiveOfASpaceWithADestroyedAccount(t *testing.T) {
	for _, tc := range []struct {
		name, box, destroyed string
		kept                 []string
	}{
		{"the default account", "work", "trial", []string{"work"}},
		{"an account that a box selects", "work", "work", []string{"trial"}},
		{"the last account", "trial", "trial", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disk, boot := fixture(t)
			boot.UID, boot.GID = os.Getuid(), os.Getgid()
			if tc.name != "the last account" {
				raw, err := yaml.Marshal(account.New(boot.Name, "work"))
				if err != nil {
					t.Fatal(err)
				}
				nativeTestFile(t, disk, "config/accounts/work.yaml", string(raw))
				nativeTestFile(t, disk, "account-state/work/claude/history", "work history\n")
			}
			box, err := yaml.Marshal(agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "coder", Space: boot.Name, Agent: "claude", Account: tc.box, Image: "img:1"})
			if err != nil {
				t.Fatal(err)
			}
			nativeTestFile(t, disk, "config/boxes/coder.yaml", string(box))
			if err := WriteState(t.Context(), stateFile(t), disk, boot); err != nil {
				t.Fatalf("setup: export before the destroy: %v", err)
			}

			// What a finished destroy leaves: no manifest and no native state.
			if err := os.Remove(filepath.Join(disk, "config/accounts", tc.destroyed+".yaml")); err != nil {
				t.Fatal(err)
			}
			nativeTestFile(t, disk, "config/accounts/"+tc.destroyed+".lock", "")
			if _, err := os.Stat(filepath.Join(disk, "account-state", tc.destroyed)); err != nil {
				t.Fatal(err)
			}
			// Files left under the destroyed name are never exported.
			if err := WriteState(t.Context(), stateFile(t), disk, boot); err == nil || !strings.Contains(err.Error(), "undeclared account") {
				t.Fatalf("export with files of an undeclared account: %v", err)
			}
			if err := os.RemoveAll(filepath.Join(disk, "account-state", tc.destroyed)); err != nil {
				t.Fatal(err)
			}

			state := stateFile(t)
			if err := WriteState(t.Context(), state, disk, boot); err != nil {
				t.Fatalf("export: %v", err)
			}
			var archive bytes.Buffer
			if err := Write(t.Context(), &archive, *boot, state); err != nil {
				t.Fatal(err)
			}
			restored := stateFile(t)
			m, bundle, err := Read(t.Context(), &archive, restored)
			if err != nil {
				t.Fatalf("read the archive: %v", err)
			}
			target, next := t.TempDir(), *boot
			next.DiskID, next.DiskUUID = strings.Repeat("1", 32), "new-uuid"
			if err := os.Mkdir(filepath.Join(target, "account-state"), 0o700); err != nil {
				t.Fatal(err)
			}
			if _, err := restored.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			if err := RestoreState(t.Context(), restored, target, &next, m.StateSHA256, m.StateSize); err != nil {
				t.Fatalf("restore: %v", err)
			}
			if _, err := controller.PublishStore(target, &next, *bundle); err != nil {
				t.Fatalf("publish: %v", err)
			}

			if bundle.Settings.DefaultAccount != "trial" {
				t.Errorf("default account = %q", bundle.Settings.DefaultAccount)
			}
			if got, err := os.ReadFile(filepath.Join(target, "config/boxes/coder.yaml")); err != nil || !bytes.Equal(got, box) {
				t.Errorf("the box changed: %v\n%s", err, got)
			}
			for _, gone := range []string{"config/accounts/" + tc.destroyed + ".yaml", "account-state/" + tc.destroyed} {
				if _, err := os.Lstat(filepath.Join(target, gone)); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("%s came back: %v", gone, err)
				}
			}
			for _, name := range tc.kept {
				for _, file := range []string{"config/accounts/" + name + ".yaml", "account-state/" + name + "/claude/history"} {
					want, err := os.ReadFile(filepath.Join(disk, file))
					if err != nil {
						t.Fatal(err)
					}
					if got, err := os.ReadFile(filepath.Join(target, file)); err != nil || !bytes.Equal(got, want) {
						t.Errorf("%s of the other account changed: %v", file, err)
					}
				}
			}
		})
	}
}
