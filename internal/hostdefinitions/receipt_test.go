package hostdefinitions

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/hostcatalog"
	"github.com/leogr/yoloctl/internal/safepath"
)

func libraryFixture(t *testing.T, root string) Library {
	t.Helper()
	catalog, err := Inventory(t.Context(), root, "dev", digest([]byte("builtins")))
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func definitionFixture(t *testing.T, root, name, value string) {
	t.Helper()
	if err := safepath.WriteFile(root, "features/"+name+".yaml", []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAbandonPublishedDefinitions(t *testing.T) {
	for _, abandon := range []string{"keep", "restore"} {
		t.Run(abandon, func(t *testing.T) {
			root, source := t.TempDir(), t.TempDir()
			for _, name := range []string{"first", "edited"} {
				definitionFixture(t, root, name, "old "+name)
				definitionFixture(t, source, name, "incoming "+name)
			}
			definitionFixture(t, source, "added", "incoming added")
			local, incoming := libraryFixture(t, root), libraryFixture(t, source)
			scope := digest([]byte("destination work"))
			review, err := Compare(incoming, local, scope)
			if err != nil {
				t.Fatal(err)
			}
			plan := review.Plan
			for i, item := range review.Items {
				plan.Decisions[i].Choice = Replace
				if item.Local == "" {
					plan.Decisions[i].Choice = Add
				}
			}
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
			// Native bootstrap has failed. Later someone edits one replacement.
			definitionFixture(t, root, "edited", "later local edit")
			receipt, err = LoadReceipt(root, "work")
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := receipt.Abandon(t.Context(), lock, abandon, &out); err != nil {
				t.Fatal(err)
			}
			want := "incoming first"
			if abandon == "restore" {
				want = "old first"
				if _, err := os.Stat(filepath.Join(root, "features/added.yaml")); !os.IsNotExist(err) {
					t.Fatalf("Add was not undone: %v", err)
				}
				if !strings.Contains(out.String(), "feature/edited: preserved") || !strings.Contains(out.String(), "feature/first: restored") {
					t.Fatalf("outcomes missing: %s", &out)
				}
			}
			for name, expected := range map[string]string{"first": want, "edited": "later local edit"} {
				raw, err := os.ReadFile(filepath.Join(root, "features", name+".yaml"))
				if err != nil || string(raw) != expected {
					t.Fatalf("%s = %q, want %q; %v", name, raw, expected, err)
				}
			}
		})
	}
}

func TestLibraryRoundTripAndUnregisteredFiles(t *testing.T) {
	root := t.TempDir()
	seed := map[string]string{
		"agents/myagent.yaml":              "# profile\n",
		"features/myfeature.yaml":          "# feature\n",
		"capabilities/mycap.yaml":          "# capability\n",
		"recipes/mine.yaml":                "# recipe\n",
		"recipes/screens/mine.yaml":        "# screen\n",
		"box-templates/mine/manifest.yaml": "agent: none\n",
		"box-roles/unused/role.md":         "excluded legacy role\n",
		"tui.yaml":                         "# tui settings\n",
		"context.yaml":                     "context excluded\n",
		"chat/member/client.toml":          "credentials excluded\n",
	}
	for path, content := range seed {
		if err := safepath.WriteFile(root, path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	library := libraryFixture(t, root)
	if len(library.Items) != 7 {
		t.Fatalf("got %d user items", len(library.Items))
	}
	var tar bytes.Buffer
	if err := Write(t.Context(), &tar, library); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(tar.Bytes(), []byte("excluded")) {
		t.Fatal("a file outside the registered catalogs was archived")
	}
	imported, err := Read(t.Context(), &tar)
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := Materialize(t.Context(), dest, imported.Items); err != nil {
		t.Fatal(err)
	}
	for path, expected := range seed {
		if strings.Contains(expected, "excluded") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dest, path))
		if err != nil || string(raw) != expected {
			t.Fatalf("returned wrong %s bytes: %q, %v", path, raw, err)
		}
	}
}

func TestResumeAfterTemplateExchangeBeforeReceiptWrite(t *testing.T) {
	root, source := t.TempDir(), t.TempDir()
	for _, fixture := range []struct {
		root     string
		manifest string
	}{
		{root, "agent: none\nrole: architect\n"},
		{source, "agent: none\nrole: dev\n"},
	} {
		dir := "box-templates/worker/"
		if err := safepath.WriteFile(fixture.root, dir+"manifest.yaml", []byte(fixture.manifest), 0600); err != nil {
			t.Fatal(err)
		}

	}
	incoming, local := libraryFixture(t, source), libraryFixture(t, root)
	scope := digest([]byte("restore work"))
	review, err := Compare(incoming, local, scope)
	if err != nil {
		t.Fatal(err)
	}
	plan := review.Plan
	plan.Decisions[0].Choice = Replace
	_, changes, err := Select(review, plan, incoming, local)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := hostcatalog.Acquire(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	receipt, err := Begin(t.Context(), lock, "work", strings.Repeat("b", 32), scope, plan, local, changes)
	if err != nil {
		t.Fatal(err)
	}
	p := &receipt.Publications[0]
	p.Status = publishing
	if err := receipt.save(lock); err != nil {
		t.Fatal(err)
	}
	live, err := liveLocation(p.Key)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishDefinition(lock, p.Key, live, p.Stage, p.Previous); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "box-templates/worker/manifest.yaml")); err != nil || string(raw) != "agent: none\nrole: dev\n" {
		t.Fatalf("new template role was not exchanged: %q, %v", raw, err)
	}
	again, err := LoadReceipt(root, "work")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.Prospect(lock, plan, scope, incoming, libraryFixture(t, root)); err != nil {
		t.Fatal(err)
	}
	if err := again.Apply(t.Context(), lock, io.Discard); err != nil {
		t.Fatal(err)
	}
	if again.Publications[0].Status != published {
		t.Fatal("previous exchange was not confirmed")
	}
	if err := again.Abandon(t.Context(), lock, "restore", io.Discard); err != nil {
		t.Fatal(err)
	}
	after := libraryFixture(t, root)
	if len(after.Items) != 1 || after.Items[0].SHA256 != local.Items[0].SHA256 {
		t.Fatal("template and role were not restored together")
	}
}

// The Finder leaves .DS_Store in a folder it shows. A template folder somebody
// looked at can still be replaced by an import. Any other extra file refuses:
// the replaced folder is deleted with everything in it.
func TestImportReplacesATemplateFolderTheFinderOpened(t *testing.T) {
	for _, c := range []struct {
		extra   string
		refused bool
	}{{"", false}, {".DS_Store", false}, {".DS_Store/notes", true}, {".git", true}, {"notes.md", true}} {
		t.Run("with "+c.extra, func(t *testing.T) {
			root, source := t.TempDir(), t.TempDir()
			t.Setenv("YOLOCTL_HOME", root)
			for dir, agent := range map[string]string{root: "agent: none\n", source: "agent: claude\n"} {
				if err := safepath.WriteFile(dir, "box-templates/shared/manifest.yaml", []byte(agent), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if c.extra != "" {
				if err := safepath.WriteFile(root, "box-templates/shared/"+c.extra, []byte("extra"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			local, incoming := libraryFixture(t, root), libraryFixture(t, source)
			scope := digest([]byte("destination work"))
			review, err := Compare(incoming, local, scope)
			if err != nil {
				t.Fatal(err)
			}
			plan := review.Plan
			for i := range plan.Decisions {
				plan.Decisions[i].Choice = Replace
			}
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
			if err == nil {
				err = receipt.Apply(t.Context(), lock, io.Discard)
			}
			if err == nil {
				err = receipt.Complete(lock)
			}
			if c.refused != (err != nil) {
				t.Fatalf("refused = %v, got %v", c.refused, err)
			}
			want := "agent: claude\n"
			if c.refused {
				want = "agent: none\n"
			}
			if raw, err := os.ReadFile(filepath.Join(root, "box-templates", "shared", "manifest.yaml")); err != nil || string(raw) != want {
				t.Fatalf("template: %v\n%s", err, raw)
			}
			if _, err := os.Stat(filepath.Join(root, "box-templates", "shared", c.extra)); c.refused && err != nil {
				t.Fatalf("the refused import removed %s: %v", c.extra, err)
			}
			if entries, err := os.ReadDir(filepath.Join(root, "box-templates")); err != nil || !c.refused && len(entries) != 1 {
				t.Fatalf("the replaced folder stayed behind: %v %v", entries, err)
			}
		})
	}
}
