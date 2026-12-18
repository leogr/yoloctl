package agentbox

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/safepath"
)

// Run in the isolated native disk and registry of the projection test.
func exercisePreviousRequirements(t *testing.T, image string, models *modelcatalog.PreparedModels) {
	old := readInstalledCodexTeamText
	defer func() { readInstalledCodexTeamText = old }()
	readInstalledCodexTeamText = func(c *Config) (string, error) {
		inputs, err := readPromptInputs(Mode(c), readEmbeddedPrompt)
		if err != nil {
			return "", err
		}
		body, err := renderPrompt(inputs, c)
		return string(body), err
	}
	for _, mode := range []string{ModeSolo, ModeTeam} {
		for _, kind := range []string{"personal", "changed", "missing", "invalid", "mismatched", "equal", "verified", "receipt lost", "absent", "symlink", "late failure", "directory"} {
			t.Run(mode+"/"+kind, func(t *testing.T) {
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				read := func(path string) []byte { t.Helper(); b, err := os.ReadFile(path); must(err); return b }
				fixture := func(set, file string) []byte { return read(filepath.Join("testdata/upgrade/codex", set, file)) }
				set := "verified"
				if kind == "personal" {
					set = kind
				}
				// Exercise the post-conversion declaration, keeping its explicit mount.
				raw := bytes.Replace(fixture(set, "declaration.yaml"), []byte("no_default_prompt: true\n"), nil, 1)
				cfg, err := ParseManifest(raw)
				must(err)
				if mode == ModeTeam {
					cfg.Features = []string{boxskills.TeamFeature}
				}
				storage, rel, receipt, err := codexProjectionPaths(cfg)
				must(err)
				must(storage.Ensure(cfg.Name, []string{agentnpm.CodexDataFolder}))
				file := filepath.Join(storage.Disk, rel)
				leaf := filepath.Dir(file)
				ownerPath := codexRequirementsOwnerPath(receipt)
				write := func(rel string, data []byte) { t.Helper(); must(safepath.WriteFile(storage.Disk, rel, data, 0o600)) }
				remove := func(rel string) {
					t.Helper()
					err := os.Remove(filepath.Join(storage.Disk, rel))
					if !os.IsNotExist(err) {
						must(err)
					}
				}
				for _, name := range []string{rel, ownerPath, receipt, filepath.Join(filepath.Dir(rel), "neighbour")} {
					remove(name)
				}
				var notice bytes.Buffer
				allocate := func() error {
					opts := &container.RunOptions{Image: image}
					err := prepareCodexProjection(cfg, opts, models, &notice)
					if err == nil && !slices.Contains(opts.Env, codexProjectionEnabled) {
						t.Fatal("managed link disabled")
					}
					return err
				}
				preview := func() error {
					return PreviewCodexReplacement(cfg, agentboximage.RuntimeImage{Reference: image, Models: models})
				}
				if set == "verified" {
					write(ownerPath, fixture(set, "owner.json"))
					if kind != "receipt lost" {
						write(receipt, fixture(set, "projection.json"))
					}
				}
				body := fixture(set, "requirements.toml")
				if kind == "changed" {
					body = fixture("personal", "requirements.toml")
				}
				switch kind {
				case "absent":
				case "symlink":
					must(os.WriteFile(filepath.Join(leaf, "neighbour"), body, 0o600))
					must(os.Symlink("neighbour", file))
				case "directory":
					must(os.Mkdir(file, 0o700))
				case "equal":
					must(allocate())
					body = read(file)
					remove(ownerPath)
				default:
					write(rel, body)
				}
				switch kind {
				case "personal":
					if !errors.Is(preview(), errCodexRequirementsExplicitMount) || !errors.Is(allocate(), errCodexRequirementsExplicitMount) || !bytes.Equal(read(file), body) || notice.Len() != 0 {
						t.Fatal("explicit mount not preserved")
					}
					cfg.DataMounts = nil
				case "missing":
					remove(ownerPath)
				case "invalid":
					write(ownerPath, []byte("{"))
				case "mismatched":
					write(ownerPath, bytes.Replace(fixture(set, "owner.json"), []byte("000c"), []byte("000d"), 1))
				case "late failure":
					remove(ownerPath)
					remove(receipt)
					must(os.Mkdir(filepath.Join(storage.Disk, receipt), 0o700))
				case "directory":
					if preview() == nil || allocate() == nil || notice.Len() != 0 {
						t.Fatal("directory was not protected")
					}
					return
				}
				absent := kind == "absent"
				overwrite := !absent && kind != "verified" && kind != "receipt lost"
				if !absent && kind != "symlink" {
					must(os.Link(file, filepath.Join(leaf, "neighbour")))
				}
				before, err := os.Lstat(file)
				if !absent {
					must(err)
				}
				must(preview())
				after, err := os.Lstat(file)
				if absent && !os.IsNotExist(err) || !absent && (err != nil || !os.SameFile(before, after) || !bytes.Equal(read(file), body)) {
					t.Fatal("preview mutated file")
				}
				if overwrite {
					if _, err := ReadMatchingCodexProjection(cfg, image, ""); err == nil && kind != "personal" && kind != "late failure" {
						t.Fatal("unverified file looked managed")
					}
				}
				err = allocate()
				if kind == "late failure" {
					if err == nil {
						t.Fatal("receipt write succeeded")
					}
					remove(receipt)
				} else {
					must(err)
				}
				want := ""
				if overwrite {
					want = fmt.Sprintf(codexRequirementsOverwriteNotice+"\n", cfg.Name)
				}
				if notice.String() != want {
					t.Fatalf("notice %q, want %q", notice.String(), want)
				}
				info, err := os.Lstat(file)
				must(err)
				stat := info.Sys().(*syscall.Stat_t)
				if overwrite && os.SameFile(before, info) || !info.Mode().IsRegular() || info.Mode().Perm() != 0o400 || int(stat.Uid) != storage.UID || int(stat.Gid) != storage.GID {
					t.Fatalf("requirements identity %v", info)
				}
				if !absent && !bytes.Equal(read(filepath.Join(leaf, "neighbour")), body) {
					t.Fatal("neighbour modified")
				}
				entries, err := os.ReadDir(leaf)
				must(err)
				if absent && len(entries) != 1 || !absent && len(entries) != 2 {
					t.Fatal("unexpected file retained")
				}
				hash, owner, err := verifiedCodexRequirements(cfg, storage, rel, ownerPath, false)
				must(err)
				if hash == "" || hash != owner.SHA || overwrite && owner.PreviousSHA != "" || !bytes.Contains(read(file), []byte("yoloctl prompt v1 ("+mode+",")) {
					t.Fatal("wrong owner or prompt")
				}
				notice.Reset()
				must(allocate())
				state, err := ReadMatchingCodexProjection(cfg, image, "")
				must(err)
				if state == nil || state.RequirementsSHA != hash || !state.TeamText || notice.Len() != 0 {
					t.Fatalf("retry %#v, %q", state, notice.String())
				}
			})
		}
	}
}
