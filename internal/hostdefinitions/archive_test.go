package hostdefinitions

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestHostArchiveRefusesUnownedMembers(t *testing.T) {
	key := Key{Kind: Feature, Name: "demo"}
	item := Item{Key: key, Files: []File{newFile("demo.yaml", []byte("name: demo\n"))}}
	item.SHA256 = item.fileDigest()
	for _, name := range []string{"traversal", "link", "duplicate", "case collision", "undeclared member"} {
		t.Run(name, func(t *testing.T) {
			library := Library{Items: []Item{item}, Version: "dev", Builtins: digest(nil)}
			path := itemPath(key, item.Files[0].Name)
			mode := byte(tar.TypeReg)
			switch name {
			case "traversal":
				path = "host-definitions/feature/demo/../../tui.yaml"
			case "link":
				mode = tar.TypeSymlink
			case "duplicate":
				library.Items = append(library.Items, item)
			case "case collision":
				upper := Item{Key: Key{Kind: Feature, Name: "Demo"}, Files: []File{newFile("Demo.yaml", []byte("# other"))}}
				upper.SHA256 = upper.fileDigest()
				library.Items = append(library.Items, upper)
			}
			raw, err := json.Marshal(library)
			if err != nil {
				t.Fatal(err)
			}
			var data bytes.Buffer
			tw := tar.NewWriter(&data)
			if err := writeFile(tw, indexName, raw); err != nil {
				t.Fatal(err)
			}
			if mode == tar.TypeSymlink {
				if err := tw.WriteHeader(&tar.Header{Name: path, Typeflag: mode, Mode: 0600, Linkname: "elsewhere"}); err != nil {
					t.Fatal(err)
				}
			} else if err := writeFile(tw, path, item.Files[0].Data); err != nil {
				t.Fatal(err)
			}
			if name == "undeclared member" {
				if err := writeFile(tw, path, item.Files[0].Data); err != nil {
					t.Fatal(err)
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := Read(t.Context(), &data); err == nil || len(got.Items) > 0 {
				t.Fatalf("unsafe library returned: %v", err)
			}
		})
	}
}

func TestReviewRejectsStalePlanBeforePublication(t *testing.T) {
	root, source := t.TempDir(), t.TempDir()
	definitionFixture(t, root, "demo", "local")
	definitionFixture(t, source, "demo", "incoming")
	incoming, local := libraryFixture(t, source), libraryFixture(t, root)
	review, err := Compare(incoming, local, "scope")
	if err != nil {
		t.Fatal(err)
	}
	plan := review.Plan
	plan.Decisions[0].Choice = Replace
	definitionFixture(t, root, "demo", "changed locally")
	fresh := libraryFixture(t, root)
	review, err = Compare(incoming, fresh, "scope")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Select(review, plan, incoming, fresh); err == nil || !strings.Contains(err.Error(), "changed after review") {
		t.Fatalf("accepted stale plan: %v", err)
	}
}
