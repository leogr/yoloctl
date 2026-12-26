package agentbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestRoleSelectionAndEdits(t *testing.T) {
	root := t.TempDir()
	wd, _, err := NewHostWorkdir(root)
	if err != nil {
		t.Fatal(err)
	}
	c := Config{Name: "worker", Space: "dev", Agent: "claude", Workdir: wd, Role: wd.ContainerPath()}
	if err := SelectRole(&c); err == nil || !strings.Contains(err.Error(), "put the role in the project folder") {
		t.Fatalf("missing file: %v", err)
	}
	file := filepath.Join(root, "ROLE.md")
	if err := os.WriteFile(file, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SelectRole(&c); err != nil || *c.RoleText != "first" {
		t.Fatalf("workdir: %v", err)
	}
	if err := os.WriteFile(file, []byte("next"), 0600); err != nil {
		t.Fatal(err)
	}
	edited := c
	if err := SelectEditedRole(&c, &edited); err != nil || *edited.RoleText != "first" {
		t.Fatal("unrelated edit reread the source")
	}
	edited.RoleText = new(string)
	if err := SelectEditedRole(&c, &edited); err == nil || !strings.Contains(err.Error(), "role_text is written by yoloctl; to refresh it run yoloctl box set worker --space dev --role ") {
		t.Fatal("accepted injected role")
	}
	if err := SelectRole(&edited); err != nil || *edited.RoleText != "next" {
		t.Fatalf("refresh: %v", err)
	}
	edited.Mounts = []Mount{{Source: root, Target: "/custom"}}
	edited.Role = "/custom"
	edited.RoleText = new(string)
	if err := SelectEditedRole(&c, &edited); err != nil || *edited.RoleText != "next" {
		t.Fatalf("bind: %v", err)
	}
	edited.Mounts = []Mount{{Type: MountTypeTmpfs, Target: wd.ContainerPath()}}
	edited.Role = c.Role
	if err := SelectRole(&edited); err == nil {
		t.Fatal("tmpfs selected from a hidden workdir")
	}
	edited.Role = "/usr/local/share/yoloctl/skills/yolo-team/roles/dev"
	if err := SelectRole(&edited); err == nil || !strings.Contains(err.Error(), "yoloctl box set worker --role dev --space dev") {
		t.Fatalf("retired role: %v", err)
	}
	edited.Role = "dev"
	if err := SelectEditedRole(&c, &edited); err != nil || edited.RoleText != nil {
		t.Fatalf("built-in: %v", err)
	}
	edited.Role = ""
	if err := SelectEditedRole(&c, &edited); err != nil || edited.RoleText != nil {
		t.Fatalf("clear: %v", err)
	}
	if err := os.Symlink(root, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	c.Role += "/link"
	if err := SelectRole(&c); err == nil {
		t.Fatal("followed a symlink")
	}
}

func TestRoleSelectionUsesOnlyGrantedSources(t *testing.T) {
	const child = "YOLOCTL_TEST_PROMPT_ROLE_SOURCE"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRoleSelectionUsesOnlyGrantedSources$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	disk, grant := t.TempDir(), t.TempDir()
	config := filepath.Join(disk, "config")
	must(os.Mkdir(config, 0700))
	uid, gid := os.Geteuid(), os.Getegid()
	if uid == 0 {
		uid = 1000
	}
	if gid == 0 {
		gid = 1000
	}
	must(spaceenv.Configure(spaceenv.Context{Schema: 1, Space: "work", DiskID: NewIdentity(), DiskUUID: "fixture", DiskMount: disk, ConfigDir: config, CatalogDir: spaceenv.CatalogRoot, HostConfigRoot: filepath.Join(disk, "host"), UID: uid, GID: gid, Bundle: "fixture", Generation: "fixture", Mounts: []spaceenv.Mount{{Source: grant}}}))
	spaceenv.UseCatalogSnapshot(filepath.Join(disk, "catalogs"))
	c := &Config{Name: "worker", Space: "work", Agent: "claude", Account: "shared", Image: "local/fixture", Workdir: NewEphemeralWorkdir(), DataMounts: boxdata.Declarations{"writers": boxdata.ReadOnly}}
	storage, err := dataStorage(c)
	must(err)
	must(storage.Ensure(c.Name, []string{"writers"}))
	rel, err := layout.BoxDataLeafRelative(c.Name, "writers")
	must(err)
	file := filepath.Join(disk, rel, "ROLE.md")
	must(os.WriteFile(file, []byte("selected from data"), 0600))
	c.Role = filepath.Join(layout.BoxDataGuestRoot, "writers")
	must(EnsureRoleSelected(c))
	saved, err := Load(c.Space, c.Name)
	must(err)
	if saved.RoleText == nil || *saved.RoleText != "selected from data" {
		t.Fatal("old role was not stored")
	}
	must(os.WriteFile(file, []byte("later text"), 0600))
	must(EnsureRoleSelected(saved))
	if *saved.RoleText != "selected from data" {
		t.Fatal("an allocation reselected a saved role")
	}
	c.DataMounts = nil
	if err := SelectRole(c); err == nil {
		t.Fatal("read an inactive data leaf")
	}
	project := filepath.Join(grant, "project")
	must(os.Mkdir(project, 0700))
	must(os.WriteFile(filepath.Join(project, "ROLE.md"), []byte("project"), 0600))
	c.Role = "/roles"
	c.Mounts = []Mount{{Source: project, Target: c.Role}}
	must(SelectRole(c))
	if *c.RoleText != "project" {
		t.Fatal("wrong bind")
	}
	// The role is read at the share's place. The VM has another one at the
	// share's name.
	vm := t.TempDir()
	vmapi.SharePlace = func(share string) string { return vm + strings.TrimPrefix(share, grant) }
	must(os.Mkdir(filepath.Join(vm, "project"), 0700))
	must(os.WriteFile(filepath.Join(vm, "project", "ROLE.md"), []byte("shared"), 0600))
	must(SelectRole(c))
	if *c.RoleText != "shared" {
		t.Fatal("read the VM's own role: " + *c.RoleText)
	}
	must(os.Remove(filepath.Join(vm, "project", "ROLE.md")))
	if err := SelectRole(c); err == nil || strings.Contains(err.Error(), vm) {
		t.Fatalf("a role that is only in the VM: %v", err)
	}
	c.Mounts[0].Source = filepath.Dir(file)
	if err := SelectRole(c); err == nil {
		t.Fatal("read a bind outside the grant")
	}
}
