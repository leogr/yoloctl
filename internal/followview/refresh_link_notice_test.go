package followview

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestFollowRefreshClearsRecoveredFileLinkNotice(t *testing.T) {
	const destination = "pages/next.md"
	m, path := fileModel(t, "[next]("+destination+")", Markdown)
	root := filepath.Dir(path)
	dir := filepath.Join(root, "pages")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, destination), []byte("linked page"))
	c := filelink.Context{Mode: "vm", Space: "dev", Root: root, Base: root}
	m.opts.Navigation = &filelink.Navigator{Context: c}
	m.opts.FileSearch = &filelink.Search{
		Default: c, Document: &c,
		Grants: func(context.Context) ([]string, error) { return []string{root}, nil },
		Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
			results := map[filelink.Target]error{}
			for _, target := range targets {
				_, results[target] = os.Stat(target.Path)
			}
			return results, nil
		},
	}
	applyWork(t, m, m.work(false, true))
	_, act, ok := m.pointAt(0, 0)
	if !ok || act.Kind != markdownview.IntentLocalFile {
		t.Fatalf("fixture link %+v", act)
	}
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	applyWork(t, m, m.activateLink(act))
	if !strings.Contains(ansi.Strip(m.View().Content), refreshFileLinks) {
		t.Fatal("missing advice", m.notice)
	}
	if err := os.Rename(dir+".old", dir); err != nil {
		t.Fatal(err)
	}
	applyWork(t, m, key(m, 'r', 0))
	_, act, ok = m.pointAt(0, 0)
	if !ok || act.Kind != markdownview.IntentLocalFile {
		t.Fatalf("r did not restore link %+v", act)
	}
	if strings.Contains(ansi.Strip(m.View().Content), refreshFileLinks) {
		t.Fatalf("r restored the link but footer still says %q", m.notice)
	}

	// A refresh clears only the stale link advice, even if a separate read fails.
	m.notice = "Copied displayed text"
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	applyWork(t, m, key(m, 'r', 0))
	if m.notice != "Copied displayed text" || m.stale == "" {
		t.Fatalf("refresh lost unrelated notice or read failure: %q, %q", m.notice, m.stale)
	}
}
