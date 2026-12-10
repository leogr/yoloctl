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
		"plain/airc/cache": "unmanaged", "plain/inactive/data": "inactive", "coder/chat-member/notes": "member notes",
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
