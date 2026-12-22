package followview

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// bughuntPoll is the once-a-second check of the file, without its timer.
func bughuntPoll(t *testing.T, m *Model) {
	t.Helper()
	_, cmd := m.Update(pollMsg{})
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("control: the poll scheduled no read")
	}
	drive(t, m, batch[1])
}

// Hunt F, finding 13. A click on a link does nothing, without a word, when
// the file changes while the link is checked.
func TestBughuntF13ClickDuringAnUnrelatedEditSaysSomething(t *testing.T) {
	const text = "[report](report.md)\n\nan agent writes below\n"
	m, path := fileModel(t, text, Markdown)
	c := filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"}
	m.opts.Navigation = &filelink.Navigator{Context: c}
	m.opts.FileSearch = &filelink.Search{Default: c, Document: &c,
		Grants: func(context.Context) ([]string, error) { return []string{"/p"}, nil },
		Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
			out := map[filelink.Target]error{}
			for _, target := range targets {
				out[target] = nil
			}
			return out, nil
		}}
	opened := 0
	m.opts.OpenFile = func(filelink.Target) tea.Cmd { return func() tea.Msg { opened++; return nil } }
	applyWork(t, m, m.work(false, true))
	click := func() tea.Cmd {
		for _, row := range m.view.rows {
			for _, run := range row.Runs {
				if run.Act.Kind == markdownview.IntentLocalFile {
					return m.activateLink(run.Act)
				}
			}
		}
		t.Fatal("control: no active link")
		return nil
	}
	drive(t, m, click())
	if opened != 1 {
		t.Fatalf("control: an undisturbed click opened %d files", opened)
	}
	found := click()() // the search has answered, its message is on its way
	writeFixture(t, path, []byte(text+"one more line\n"))
	bughuntPoll(t, m)
	_, cmd := m.Update(found)
	drive(t, m, cmd)
	if opened != 2 {
		t.Fatalf("the click opened %d files, notice %q", opened, m.notice)
	}
}

// A click whose exact-target check is underway keeps its selected target even
// when the source document's label or destination changes during that check.
func TestBughuntF13DirectCheckKeepsClickedTargetAcrossEdit(t *testing.T) {
	for _, searched := range []bool{false, true} {
		name := "navigator"
		if searched {
			name = "search"
		}
		t.Run(name, func(t *testing.T) {
			for _, stale := range []bool{false, true} {
				m, path := fileModel(t, "[report](report.md)\n\nworking\n", Markdown)
				c := filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"}
				probe := func(_ context.Context, targets []filelink.Target) map[filelink.Target]error {
					out := map[filelink.Target]error{}
					for _, target := range targets {
						out[target] = nil
					}
					return out
				}
				m.opts.Navigation = &filelink.Navigator{Context: c, Probe: probe}
				if searched {
					m.opts.FileSearch = &filelink.Search{Default: c, Document: &c,
						Grants: func(context.Context) ([]string, error) { return []string{"/p"}, nil },
						Probe: func(ctx context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
							return probe(ctx, targets), nil
						}}
				}
				var opened []string
				m.opts.OpenFile = func(target filelink.Target) tea.Cmd {
					return func() tea.Msg { opened = append(opened, target.Path); return nil }
				}
				applyWork(t, m, m.work(false, true))
				cmd := m.activateLink(markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "report.md"})
				if cmd == nil {
					t.Fatal("control: no active link")
				}
				result := cmd()
				if searched {
					cmd = m.finishFileSearch(result.(fileSearchMsg))
					if cmd == nil {
						t.Fatal("control: no exact-target check")
					}
					result = cmd()
				}
				writeFixture(t, path, []byte("[replacement](new.md)\n\nupdated\n"))
				bughuntPoll(t, m)
				if stale {
					m.gen++
				}
				_, next := m.Update(result)
				drive(t, m, next)
				if stale {
					if len(opened) != 0 {
						t.Fatalf("stale view opened %q", opened)
					}
				} else if len(opened) != 1 || opened[0] != "/p/report.md" {
					t.Fatalf("expected the originally selected target, opened %q, notice %q", opened, m.notice)
				}
			}
		})
	}
}
