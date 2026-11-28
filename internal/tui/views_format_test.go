package tui

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/filelink"
)

// Show never focuses a view of the file in another format: the key holds
// the resolved format, and auto resolves by the extension as follow does.
func TestFollowViewKeyKeepsTheFormat(t *testing.T) {
	link := followViewKey(filelink.Target{Mode: "vm", Space: "dev", Path: "/p/notes.md", Root: "/p"})
	for _, c := range []struct {
		format string
		same   bool
	}{{"", true}, {"auto", true}, {"markdown", true}, {"text", false}} {
		args := []string{"follow", "--link-root", "/p", "--space", "dev"}
		if c.format != "" {
			args = append(args, "--format", c.format)
		}
		k := openerViewKey(append(args, "--", "/p/notes.md"))
		if k.shows(link) != c.same || link.shows(k) != c.same {
			t.Fatalf("format %q: same view %v, want %v", c.format, k.shows(link), c.same)
		}
	}
	plain := followViewKey(filelink.Target{Mode: "vm", Space: "dev", Path: "/p/notes.txt", Root: "/p"})
	if k := openerViewKey([]string{"follow", "--link-root", "/p", "--space", "dev", "--format", "text", "--", "/p/notes.txt"}); !k.shows(plain) {
		t.Fatal("a text file's link and its --format text view differ")
	}
}

// B1's layout files are unchanged: a saved Follow slot without --format
// comes back as before; one with --format text comes back and keeps it;
// what B2a writes has no new field, so B1's strict reader reads it.
func TestSavedFollowSlotsKeepTheirFormat(t *testing.T) {
	for _, open := range [][]string{
		{"follow", "--link-root", "/p", "--space", "dev", "--", "/p/notes.md"},
		{"follow", "--link-root", "/p", "--space", "dev", "--format", "text", "--", "/p/notes.md"},
	} {
		m := layoutModel(t, "")
		keptTab(t, m, open)
		m.saveLayout("dev")
		path, _ := layoutFilePath("dev", m.layoutDisk)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(strings.TrimLeft(line, " -"), "format:") {
				t.Fatalf("saved file has a new field: %q", raw)
			}
		}
		n := layoutModel2(t, m)
		n.restoreLayout("dev")
		kept := n.keptPanes()
		if len(kept) != 1 || !slices.Equal(kept[0].pane.Args, open) {
			t.Fatalf("%v came back as %+v", open, kept)
		}
	}
}
