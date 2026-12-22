package spacearchive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"gopkg.in/yaml.v3"
)

func TestBoxDataArchiveRetainsInactiveFoldersAndResetsOnlyManagedAIRC(t *testing.T) {
	disk, boot, _ := chatFixture(t)
	box := &agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "plain", Space: boot.Name, Agent: "none", Account: "none", Image: "img:1",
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
	next.VM.Backend = "firecracker"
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
	box := agentbox.Config{SchemaVersion: agentbox.SchemaVersion, Name: "plain", Space: boot.Name, Agent: "missing-profile", Account: "trial", Image: "img:1"}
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
	// A name from someone else's archive cannot add a line to the message.
	h.Name = "box-data/coder/settings/part\nsecond\x1b"
	if err := validateBoxDataEntry(h, map[string][]byte{"coder": nil}); err == nil || strings.ContainsAny(err.Error(), "\n\x1b") || !strings.Contains(err.Error(), `part\nsecond\x1b`) {
		t.Errorf("got %q", err)
	}
}

// A Python virtualenv links to the interpreter outside its folder. The link is
// kept as it is, and its target may be missing.
func TestBoxDataArchiveKeepsAbsoluteLinksToTheOutside(t *testing.T) {
	disk, boot, _ := chatFixture(t)
	data := boxdata.Storage{Disk: disk, UID: boot.UID, GID: boot.GID}
	if err := data.Ensure("coder", []string{"tools"}); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("not archived"), 0600); err != nil {
		t.Fatal(err)
	}
	leaf := filepath.Join(layout.BoxDataRoot, "coder", "tools")
	if err := os.MkdirAll(filepath.Join(disk, leaf, "venv/bin"), 0700); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		"venv/bin/python3": "/usr/bin/python3",
		"missing":          "/no/such/file",
		"outside":          outside,
		"sibling":          layout.BoxDataGuestRoot + "/tools-other/file",
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(disk, leaf, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(layout.BoxDataGuestRoot+"/tools/venv", filepath.Join(disk, leaf, "inside")); err != nil {
		t.Fatal(err)
	}
	links["inside"] = "venv" // a link into the folder still becomes relative
	restored := restoreBoxDataFixture(t, disk, boot)
	for name, want := range links {
		if got, err := os.Readlink(filepath.Join(restored, leaf, name)); err != nil || got != want {
			t.Errorf("%s: %q, want %q (%v)", name, got, want, err)
		}
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "not archived" {
		t.Errorf("a target outside changed: %q (%v)", got, err)
	}
}

func TestBoxDataArchiveLinkLimits(t *testing.T) {
	const name = "box-data/coder/tools/a/link"
	for _, tc := range []struct {
		kind   byte
		target string
		ok     bool
	}{
		{tar.TypeSymlink, "/usr/bin/python3", true},
		{tar.TypeSymlink, "/", true},
		{tar.TypeSymlink, "../b", true},
		{tar.TypeSymlink, "/usr/../etc", false},
		{tar.TypeSymlink, "/usr/bin/", false},
		{tar.TypeSymlink, "//usr", false},
		{tar.TypeSymlink, "", false},
		{tar.TypeSymlink, "../../other", false},
		{tar.TypeSymlink, "../../../other/tools/x", false},
		{tar.TypeLink, "/usr/bin/python3", false},
		{tar.TypeLink, "box-data/other/tools/x", false},
		{tar.TypeLink, "box-data/coder/tools/x", true},
	} {
		err := validateBoxDataEntry(&tar.Header{Name: name, Typeflag: tc.kind, Linkname: tc.target}, map[string][]byte{"coder": nil})
		if (err == nil) != tc.ok {
			t.Errorf("%c %q: %v", tc.kind, tc.target, err)
		}
	}
	for _, private := range []string{"box-data/coder", "box-data/coder/tools"} {
		if validateBoxDataEntry(&tar.Header{Name: private, Typeflag: tar.TypeSymlink, Linkname: "/etc"}, map[string][]byte{"coder": nil}) == nil {
			t.Errorf("%s may be a link", private)
		}
	}
}

// An archive may come from someone else. No entry is written or read through
// a link in it, whether the link or the entry under it comes first.
func TestImportNeverFollowsAnArchivedLink(t *testing.T) {
	disk, boot, _ := chatFixture(t)
	data := boxdata.Storage{Disk: disk, UID: boot.UID, GID: boot.GID}
	if err := data.Ensure("coder", []string{"tools"}); err != nil {
		t.Fatal(err)
	}
	account := filepath.Join(disk, "account-state/trial/claude")
	if err := os.MkdirAll(account, 0700); err != nil {
		t.Fatal(err)
	}
	var clean bytes.Buffer
	if err := WriteState(t.Context(), &clean, disk, boot); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret")
	if err := os.WriteFile(secret, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	owner := func(h tar.Header) tar.Header {
		h.Uid, h.Gid, h.Format = boot.UID, boot.GID, tar.FormatPAX
		return h
	}
	for _, leaf := range []string{"box-data/coder/tools", "accounts/trial/claude"} {
		link := owner(tar.Header{Name: leaf + "/data", Typeflag: tar.TypeSymlink, Linkname: outside, Mode: 0777})
		file := owner(tar.Header{Name: leaf + "/data/x", Typeflag: tar.TypeReg, Size: 4, Mode: 0600})
		for name, entries := range map[string][]tar.Header{
			"file under a link":      {link, file},
			"folder under a link":    {link, owner(tar.Header{Name: leaf + "/data/x", Typeflag: tar.TypeDir, Mode: 0700})},
			"link over a folder":     {owner(tar.Header{Name: leaf + "/data", Typeflag: tar.TypeDir, Mode: 0700}), link, file},
			"hard link through it":   {link, owner(tar.Header{Name: leaf + "/copy", Typeflag: tar.TypeLink, Linkname: leaf + "/data/secret", Mode: 0600})},
			"hard link to the link":  {link, owner(tar.Header{Name: leaf + "/copy", Typeflag: tar.TypeLink, Linkname: leaf + "/data", Mode: 0600})},
			"hard link to the host":  {owner(tar.Header{Name: leaf + "/copy", Typeflag: tar.TypeLink, Linkname: secret, Mode: 0600})},
			"the same name replaced": {link, owner(tar.Header{Name: leaf + "/data", Typeflag: tar.TypeReg, Size: 4, Mode: 0600})},
		} {
			t.Run(leaf+" "+name, func(t *testing.T) {
				if dst, err := restoreWithEntries(t, clean.Bytes(), boot, leaf, entries); err == nil {
					t.Errorf("imported into %s", dst)
				}
				got, err := os.ReadDir(outside)
				if err != nil || len(got) != 1 {
					t.Fatalf("written through the link: %v (%v)", got, err)
				}
				if raw, err := os.ReadFile(secret); err != nil || string(raw) != "private" {
					t.Fatalf("changed through the link: %q (%v)", raw, err)
				}
			})
		}
		// The link alone is data.
		t.Run(leaf+" link alone", func(t *testing.T) {
			dst, err := restoreWithEntries(t, clean.Bytes(), boot, leaf, []tar.Header{link})
			if err != nil {
				t.Fatal(err)
			}
			restored := filepath.Join(dst, strings.Replace(leaf, "accounts/", "account-state/", 1), "data")
			if got, err := os.Readlink(restored); err != nil || got != outside {
				t.Fatalf("%q (%v)", got, err)
			}
		})
	}
}

// restoreWithEntries restores a state archive with entries added after leaf.
func restoreWithEntries(t *testing.T, clean []byte, boot *spaceconfig.Bootstrap, leaf string, entries []tar.Header) (string, error) {
	t.Helper()
	state := stateFile(t)
	in, out, added := tar.NewReader(bytes.NewReader(clean)), tar.NewWriter(state), false
	for {
		h, err := in.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := out.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(out, in); err != nil {
			t.Fatal(err)
		}
		if h.Name != leaf {
			continue
		}
		added = true
		for _, entry := range entries {
			if err := out.WriteHeader(&entry); err != nil {
				t.Fatal(err)
			}
			if _, err := out.Write(bytes.Repeat([]byte("x"), int(entry.Size))); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !added {
		t.Fatalf("the archive has no %s", leaf)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return restoreState(t, state, boot)
}

func restoreBoxDataFixture(t *testing.T, disk string, boot *spaceconfig.Bootstrap) string {
	t.Helper()
	state := stateFile(t)
	if err := WriteState(t.Context(), state, disk, boot); err != nil {
		t.Fatal(err)
	}
	dst, err := restoreState(t, state, boot)
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func restoreState(t *testing.T, state *os.File, boot *spaceconfig.Bootstrap) (string, error) {
	t.Helper()
	if _, err := state.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	sum, size, err := StateDigest(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	next := *boot
	next.VM.Backend = "firecracker"
	next.DiskID, next.DiskUUID = managedchat.NewID(), "new-box-data-disk"
	dst := t.TempDir()
	if err := os.Mkdir(filepath.Join(dst, "account-state"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := state.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	return dst, RestoreState(t.Context(), state, dst, &next, sum, size)
}

func TestCodexArchiveLeavesRoomForRegenerationAndRetainsOwnerFiles(t *testing.T) {
	// Configure the restored disk as the controller's disk only in the child.
	const child = "YOLOCTL_TEST_ARCHIVE_CODEX_ALLOCATION"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("restored disk: %v\n%s", err, out)
		}
		return
	}
	disk, boot := fixture(t)
	if os.Geteuid() != 0 {
		boot.UID, boot.GID = os.Geteuid(), os.Getegid()
	}
	const generated = "[models.new_thread]\nmodel = \"gpt-6.2-sol\"\n"
	const personal = "# user's retained requirements\n"
	const note = "keep other files in the managed folder"
	boxes := []struct {
		name     string
		file     string
		explicit bool
		wantOmit bool
	}{
		{name: "managed", file: generated, wantOmit: true},
		{name: "explicit", file: generated, explicit: true},
		{name: "retained", file: personal},
	}
	storage := boxdata.Storage{Disk: disk, UID: boot.UID, GID: boot.GID}
	for _, box := range boxes {
		cfg := &agentbox.Config{
			SchemaVersion: agentbox.SchemaVersion, Name: box.name, Space: boot.Name, Agent: "codex", Account: "trial", ID: agentbox.NewIdentity(),
			Model: "sol", Effort: "high", Image: "local/codex:fixture", Workdir: agentbox.NewEphemeralWorkdir(),
		}
		if box.explicit {
			cfg.DataMounts = boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadOnly}
		}
		declaration, err := yaml.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := safepath.WriteFile(disk, filepath.Join("config", "boxes", cfg.Name+".yaml"), declaration, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := storage.Ensure(cfg.Name, []string{agentnpm.CodexDataFolder}); err != nil {
			t.Fatal(err)
		}
		leaf := filepath.Join(layout.BoxDataRoot, cfg.Name, agentnpm.CodexDataFolder)
		for name, content := range map[string]string{agentnpm.CodexRequirementsFile: box.file, "notes": note} {
			if err := safepath.WriteFileOwned(disk, filepath.Join(leaf, name), []byte(content), 0o600, boot.UID, boot.GID); err != nil {
				t.Fatal(err)
			}
		}
		// The receipt is absent. Only the private record proves which physical
		// bytes were generated. Use the same old proof for the retained file
		// and the explicit mount to exercise the content and declaration guards.
		owner := fmt.Sprintf(`{"declaration":%q,"sha256":"%x"}`, cfg.ID, sha256.Sum256([]byte(generated)))
		path := filepath.Join("config", "state", "boxes", cfg.Name+".codex-model-resolution.json.owner")
		if err := safepath.WriteFile(disk, path, []byte(owner), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	state := stateFile(t)
	if err := WriteState(t.Context(), state, disk, boot); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := Write(t.Context(), &archive, *boot, state); err != nil {
		t.Fatal(err)
	}
	restored := stateFile(t)
	manifest, bundle, err := Read(t.Context(), &archive, restored)
	if err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.Mkdir(filepath.Join(target, "account-state"), 0o700); err != nil {
		t.Fatal(err)
	}
	next := *boot
	next.VM.Backend = "firecracker"
	next.DiskID, next.DiskUUID = agentbox.NewIdentity(), "copied-codex-boxes"
	if _, err := restored.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if err := RestoreState(t.Context(), restored, target, &next, manifest.StateSHA256, manifest.StateSize); err != nil {
		t.Fatal(err)
	}
	docs, err := bundle.Documents(&next)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(target, "config")
	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := spaceenv.Configure(spaceenv.Context{Schema: 1, Space: next.Name, DiskID: next.DiskID, DiskUUID: next.DiskUUID, DiskMount: target, ConfigDir: config, CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(target, "host"), UID: next.UID, GID: next.GID, Bundle: "fixture", Generation: "fixture"}); err != nil {
		t.Fatal(err)
	}
	spaceenv.UseCatalogSnapshot(filepath.Join(target, "catalogs"))
	table, err := modelcatalog.NormalizeCodex([]byte(`{"models":[{"slug":"gpt-6.2-sol","visibility":"list"}]}`), "0.175.0", "linux/amd64")
	if err != nil {
		t.Fatal(err)
	}
	base := "allowed_approval_policies = [\"never\"]\n"
	models := (&modelcatalog.ImageModels{CodexVersion: table.Version, Codex: table, CodexSystemRequirements: &base}).Prepared(table.Platform)
	for _, box := range boxes {
		cfg, err := agentbox.ParseManifest(docs[filepath.Join("boxes", box.name+".yaml")])
		if err != nil || cfg.Space != next.Name || cfg.Model != "sol" || cfg.Effort != "high" {
			t.Fatalf("import lost declared model or effort for %s: %+v, %v", box.name, cfg, err)
		}
		leaf := filepath.Join(layout.BoxDataRoot, box.name, agentnpm.CodexDataFolder)
		rel := filepath.Join(leaf, agentnpm.CodexRequirementsFile)
		if raw, err := os.ReadFile(filepath.Join(disk, rel)); err != nil || string(raw) != box.file {
			t.Fatalf("export changed source requirements for %s: %q, %v", box.name, raw, err)
		}
		raw, err := os.ReadFile(filepath.Join(target, rel))
		if box.wantOmit {
			if !errors.Is(err, os.ErrNotExist) {
				t.Errorf("generated requirements reached the destination as retained data: %q, %v", raw, err)
			}
		} else if err != nil || string(raw) != box.file {
			t.Errorf("import lost the owner's requirements for %s: %q, %v", box.name, raw, err)
		}
		var notice bytes.Buffer
		live := agentbox.LiveApplier{Notice: &notice}
		allocate := func() error {
			return live.PrepareCodexAllocation(cfg, &container.RunOptions{Image: "sha256:" + strings.Repeat("a", 64)}, models)
		}
		if box.explicit {
			if allocate() == nil || notice.Len() != 0 {
				t.Fatal("explicit data mount was claimed")
			}
			cfg.DataMounts = nil // removed by the person after import
		}
		for range 2 {
			if err := allocate(); err != nil {
				t.Fatal(err)
			}
		}
		want := ""
		if !box.wantOmit {
			want = "yoloctl overwrote the unverified Codex file model-resolution/requirements.toml for box " + cfg.Name + ".\n"
		}
		if notice.String() != want || !agentbox.GeneratedCodexRequirements(target, config, cfg) {
			t.Fatalf("post-import publication for %s: %q", cfg.Name, &notice)
		}
		if raw, err := os.ReadFile(filepath.Join(target, leaf, "notes")); err != nil || string(raw) != note {
			t.Errorf("import lost sibling data for %s: %q, %v", box.name, raw, err)
		}
	}
}
