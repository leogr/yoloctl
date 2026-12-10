package spacearchive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"gopkg.in/yaml.v3"
)

func TestBoxDataArchiveRetainsInactiveFoldersAndResetsOnlyManagedAIRC(t *testing.T) {
	disk, boot, _ := chatFixture(t)
	box := &agentbox.Config{SchemaVersion: 1, Name: "plain", Space: boot.Name, Agent: "none", Account: "none", Image: "img:1",
		DataMounts: boxdata.Declarations{"settings": "ro", "airc": "rw"}}
	config, err := yaml.Marshal(box)
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(disk, "config/boxes/plain.yaml", config, 0600); err != nil {
		t.Fatal(err)
	}
	data := boxdata.Storage{Disk: disk, UID: boot.UID, GID: boot.GID}
	if err := data.Ensure("plain", []string{"settings", "airc", "inactive"}); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"plain/settings/readme": "read-only", "plain/airc/cache": "unmanaged", "plain/inactive/data": "inactive",
		"coder/airc/store": "old AIRC store", "coder/chat-member/notes": "member notes",
	} {
		if err := os.WriteFile(filepath.Join(disk, layout.BoxDataRoot, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(disk, layout.BoxDataRoot, "plain", "settings")
	if err := os.Symlink(layout.BoxDataGuestRoot+"/settings/readme", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(src, "readme"), filepath.Join(src, "hard")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(src, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../readme", filepath.Join(src, "nested", "link")); err != nil {
		t.Fatal(err)
	}
	escape := filepath.Join(src, "escape")
	if err := os.Symlink("../inactive/data", escape); err != nil {
		t.Fatal(err)
	}
	if err := WriteState(t.Context(), stateFile(t), disk, boot); err == nil {
		t.Fatal("export accepted a link to a different box data folder")
	}
	if err := os.Remove(escape); err != nil {
		t.Fatal(err)
	}
	state := stateFile(t)
	if err := WriteState(t.Context(), state, disk, boot); err != nil {
		t.Fatal(err)
	}
	sum, size, err := StateDigest(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	next := *boot
	next.DiskID, next.DiskUUID = managedchat.NewID(), "independent-box-data"
	if os.Geteuid() == 0 {
		next.UID, next.GID = 1001, 1001
	}
	restore := t.TempDir()
	if err := os.Mkdir(filepath.Join(restore, "account-state"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := state.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if err := RestoreState(t.Context(), state, restore, &next, sum, size); err != nil {
		t.Fatal(err)
	}
	restoredData := boxdata.Storage{Disk: restore, UID: next.UID, GID: next.GID}
	if err := restoredData.Verify("plain", []string{"settings", "airc", "inactive"}); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(restore, layout.BoxDataRoot)
	for name, content := range map[string]string{
		"plain/settings/readme": "read-only", "plain/settings/link": "read-only", "plain/settings/hard": "read-only",
		"plain/settings/nested/link": "read-only",
		"plain/airc/cache":           "unmanaged", "plain/inactive/data": "inactive", "coder/chat-member/notes": "member notes",
	} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(raw) != content {
			t.Fatalf("restored %s = %q: %v", name, raw, err)
		}
	}
	if files, err := os.ReadDir(filepath.Join(root, "coder", managedchat.ClientDataFolder)); err != nil || len(files) != 0 {
		t.Fatalf("managed AIRC store retained old files: %v %v", files, err)
	}
}

func TestArchiveV1WithoutBoxDataStillReads(t *testing.T) {
	disk, boot := fixture(t)
	state := stateFile(t)
	if err := WriteState(t.Context(), state, disk, boot); err != nil {
		t.Fatal(err)
	}
	sum, size, err := StateDigest(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(Manifest{Version: 1, Bootstrap: *boot, StateSize: size, StateSHA256: sum})
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	z := gzip.NewWriter(&data)
	tw := tar.NewWriter(z)
	if err := tw.WriteHeader(&tar.Header{Name: "manifest.json", Typeflag: tar.TypeReg, Size: int64(len(manifest))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(manifest); err != nil {
		t.Fatal(err)
	}
	if err := writePart(t.Context(), tw, tw, "state.tar", state, size); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	got, bundle, err := Read(t.Context(), &data, stateFile(t))
	if err != nil || got.Version != 1 || bundle == nil || bundle.Settings.DefaultAccount != "trial" {
		t.Fatalf("read v1 archive: %+v, %v", got, err)
	}
}

func TestBoxDataArchiveKeepsUnclassifiedAIRCWithoutDestinationProfile(t *testing.T) {
	disk, boot, _ := chatFixture(t)
	box := agentbox.Config{SchemaVersion: 1, Name: "plain", Space: boot.Name, Agent: "missing-profile", Account: "trial", Image: "img:1"}
	config, err := yaml.Marshal(box)
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(disk, "config/boxes/plain.yaml", config, 0600); err != nil {
		t.Fatal(err)
	}
	data := boxdata.Storage{Disk: disk, UID: boot.UID, GID: boot.GID}
	if err := data.Ensure("plain", []string{"airc"}); err != nil {
		t.Fatal(err)
	}
	rel := filepath.Join(layout.BoxDataRoot, "plain", "airc", "ordinary")
	if err := os.WriteFile(filepath.Join(disk, rel), []byte("ordinary archive data"), 0600); err != nil {
		t.Fatal(err)
	}
	dst := restoreBoxDataFixture(t, disk, boot)
	if got, err := os.ReadFile(filepath.Join(dst, rel)); err != nil || string(got) != "ordinary archive data" {
		t.Fatalf("unclassified AIRC data was lost: %q, %v", got, err)
	}
}

func TestBoxDataArchiveNormalizesChangedInactiveLeafMode(t *testing.T) {
	disk, boot, _ := chatFixture(t)
	data := boxdata.Storage{Disk: disk, UID: boot.UID, GID: boot.GID}
	if err := data.Ensure("coder", []string{"inactive"}); err != nil {
		t.Fatal(err)
	}
	rel := filepath.Join(layout.BoxDataRoot, "coder", "inactive")
	leaf := filepath.Join(disk, rel)
	if err := os.WriteFile(filepath.Join(leaf, "saved"), []byte("retained bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(leaf, 0755); err != nil {
		t.Fatal(err)
	}
	dst := restoreBoxDataFixture(t, disk, boot)
	for dir, mode := range map[string]os.FileMode{leaf: 0755, filepath.Join(dst, rel): 0700} {
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("expected mode %04o at %s: %v, %v", mode, dir, info, err)
		}
		if got, err := os.ReadFile(filepath.Join(dir, "saved")); err != nil || string(got) != "retained bytes" {
			t.Fatalf("retained data changed at %s: %q, %v", dir, got, err)
		}
	}
}

func TestBoxDataArchiveRefusesParentAfterIntermediateLink(t *testing.T) {
	disk, boot, _ := chatFixture(t)
	data := boxdata.Storage{Disk: disk, UID: boot.UID, GID: boot.GID}
	if err := data.Ensure("coder", []string{"settings", "inactive"}); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(disk, layout.BoxDataRoot, "coder")
	for dest, target := range map[string]string{"hop": ".", "crossing": "hop/../inactive/saved"} {
		if err := os.Symlink(target, filepath.Join(base, "settings", dest)); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteState(t.Context(), stateFile(t), disk, boot); err == nil {
		t.Error("export accepted a symbolic link which crosses its leaf")
	}
	h := &tar.Header{Name: "box-data/coder/settings/crossing", Typeflag: tar.TypeSymlink, Linkname: "hop/../inactive/saved"}
	if err := validateBoxDataEntry(h, map[string][]byte{"coder": nil}); err == nil {
		t.Error("archive validation accepted a symbolic link with unproved containment")
	}
}

func restoreBoxDataFixture(t *testing.T, disk string, boot *spaceconfig.Bootstrap) string {
	t.Helper()
	state := stateFile(t)
	if err := WriteState(t.Context(), state, disk, boot); err != nil {
		t.Fatal(err)
	}
	sum, size, err := StateDigest(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	next := *boot
	next.DiskID, next.DiskUUID = managedchat.NewID(), "new-box-data-disk"
	dst := t.TempDir()
	if err := os.Mkdir(filepath.Join(dst, "account-state"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := state.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if err := RestoreState(t.Context(), state, dst, &next, sum, size); err != nil {
		t.Fatal(err)
	}
	return dst
}
