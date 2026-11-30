package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spacearchive"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

func TestSpaceImportRetriesBeforeBootstrap(t *testing.T) {
	home := fakeLima(t)
	disk := t.TempDir()
	project, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c, err := spaceconfig.New("source", project, "personal")
	if err != nil {
		t.Fatal(err)
	}
	c.AccountDiskUUID = "synthetic-uuid"
	boot, settings, err := spaceconfig.Split(c, os.Getuid(), os.Getgid(), "test-generation")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := strictyaml.Marshal(account.New("source", "personal"))
	if err != nil {
		t.Fatal(err)
	}
	seed := controller.StoreBundle{Schema: 1, Settings: *settings, Accounts: map[string][]byte{"personal": raw}, Boxes: map[string][]byte{}}
	if _, err := controller.PublishStore(disk, boot, seed); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(disk, "account-state"), 0700); err != nil {
		t.Fatal(err)
	}
	state, err := os.Create(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	if err := spacearchive.WriteState(t.Context(), state, disk, boot); err != nil {
		t.Fatal(err)
	}
	archive, err := os.Create(filepath.Join(t.TempDir(), "source.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if err := spacearchive.Write(t.Context(), archive, *boot, state); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	complete, err := os.ReadFile(state.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name     string
		previous []byte
	}{
		{"partial", []byte("partial state")},
		{"complete", complete},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			name, previous := scenario.name, scenario.previous
			// The on-disk checkpoint after interruption between the O_EXCL open,
			// copy and bootstrap publication, before any VM or disk allocation.
			if err := saveControllerSeed(name, &seed); err != nil {
				t.Fatal(err)
			}
			dest, err := layout.SpaceBundleDir(name)
			if err != nil {
				t.Fatal(err)
			}
			for file, contents := range map[string][]byte{"import-state.tar": previous, ".import-state-staging": []byte("partial state")} {
				if err := os.WriteFile(filepath.Join(dest, file), contents, 0600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("FAKE_LIMA_FAIL", "disk create")
			err = resourceCommand(t, "space", "import", name, archive.Name(), "--backend", "lima")
			saved, bootErr := spaceconfig.LoadBootstrap(name)
			calls, _ := os.ReadFile(filepath.Join(home, "calls"))
			if err == nil || !strings.Contains(err.Error(), "allocate import disk") || bootErr != nil ||
				!strings.Contains(string(calls), "disk create") {
				t.Fatalf("retry error=%v bootstrap=%v Lima calls=%q", err, bootErr, calls)
			}
			if _, err := os.Lstat(filepath.Join(dest, ".import-state-staging")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("staging file remains after publishing: %v", err)
			}
			if saved.Import == nil {
				t.Fatal("bootstrap lost the pending import")
			}
			staged, err := openImportState(dest)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = staged.Close() })
			sum, size, err := spacearchive.StateDigest(t.Context(), staged)
			if err != nil || sum != saved.Import.SHA256 || size != saved.Import.Size {
				t.Fatalf("staged payload differs from bootstrap: %s %d %v", sum, size, err)
			}
			if err := resourceCommand(t, "space", "import", name, archive.Name(), "--backend", "lima"); err == nil ||
				!strings.Contains(err.Error(), "destination space already exists") {
				t.Fatalf("import replaced a published destination: %v", err)
			}
		})
	}
}

func TestPublishImportStateRefusesExistingSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "preserved")
	if err := os.WriteFile(outside, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(dir, "import-state.tar")
	if err := os.Symlink(outside, payload); err != nil {
		t.Fatal(err)
	}
	if err := publishImportState(dir, strings.NewReader("replacement")); err == nil {
		t.Fatal("accepted a symlink as the previous import payload")
	}
	if read, err := os.Readlink(payload); err != nil || read != outside {
		t.Fatalf("changed previous symlink: %q %v", read, err)
	}
	if read, err := os.ReadFile(outside); err != nil || string(read) != "preserve" {
		t.Fatalf("changed link target: %q %v", read, err)
	}
}
