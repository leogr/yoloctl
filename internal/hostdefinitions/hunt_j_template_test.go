package hostdefinitions

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/hostcatalog"
	"github.com/leogr/yoloctl/internal/safepath"
)

func TestHuntJImportedTemplateThenCopy(t *testing.T) {
	for _, variant := range []string{"existing-private-catalog", "existing-0755-catalog", "inherited-group"} {
		t.Run(variant, func(t *testing.T) {
			root, source := t.TempDir(), t.TempDir()
			t.Setenv("YOLOCTL_HOME", root)
			if variant == "existing-0755-catalog" {
				if err := os.Mkdir(filepath.Join(root, "box-templates"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(filepath.Join(root, "box-templates"), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if variant == "inherited-group" {
				groups, err := os.Getgroups()
				if err != nil {
					t.Fatal(err)
				}
				other := -1
				for _, group := range groups {
					if group != os.Getegid() {
						other = group
						break
					}
				}
				if other < 0 {
					t.Skip("need a supplementary group different from the primary group")
				}
				if err := os.Chown(root, -1, other); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(root, os.ModeSetgid|0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := safepath.WriteFile(source, "box-templates/imported/manifest.yaml", []byte("agent: none\n"), 0600); err != nil {
				t.Fatal(err)
			}
			local, incoming := libraryFixture(t, root), libraryFixture(t, source)
			scope := digest([]byte("destination work"))
			review, err := Compare(incoming, local, scope)
			if err != nil {
				t.Fatal(err)
			}
			plan := review.Plan
			if len(plan.Decisions) != 1 {
				t.Fatalf("unexpected decisions: %+v", plan.Decisions)
			}
			plan.Decisions[0].Choice = Add
			_, changes, err := Select(review, plan, incoming, local)
			if err != nil {
				t.Fatal(err)
			}
			lock, err := hostcatalog.Acquire(t.Context(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = lock.Close() }()
			receipt, err := Begin(t.Context(), lock, "work", strings.Repeat("a", 32), scope, plan, local, changes)
			if err != nil {
				t.Fatal(err)
			}
			if err := receipt.Apply(t.Context(), lock, io.Discard); err != nil {
				t.Fatal(err)
			}
			if err := receipt.Complete(lock); err != nil {
				t.Fatal(err)
			}
			item, err := boxtemplate.ReadItem(root, boxtemplate.Key{Kind: boxtemplate.TemplateKind, Name: "imported"})
			if err != nil {
				t.Fatal(err)
			}
			catalog := filepath.Join(root, "box-templates")
			before, err := os.Stat(catalog)
			if err != nil {
				t.Fatal(err)
			}
			beforeStat := before.Sys().(*syscall.Stat_t)
			if variant == "inherited-group" && int(beforeStat.Gid) == os.Getegid() {
				t.Skip("filesystem did not inherit the parent's different group")
			}
			if _, err := boxtemplate.AddItem(lock, boxtemplate.Key{Kind: boxtemplate.TemplateKind, Name: "copied"}, item.Files); err != nil {
				t.Fatalf("import and read passed, copying in the same catalog refused: %v", err)
			}
			after, err := os.Stat(catalog)
			if err != nil {
				t.Fatal(err)
			}
			afterStat := after.Sys().(*syscall.Stat_t)
			if !os.SameFile(before, after) || before.Mode() != after.Mode() || beforeStat.Uid != afterStat.Uid || beforeStat.Gid != afterStat.Gid {
				t.Fatal("copy changed ownership or permissions of the existing host catalog")
			}
		})
	}
}
