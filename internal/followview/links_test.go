package followview

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/linkview"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestFollowBrowserPromptRequiresDeliberateVisibleApproval(t *testing.T) {
	m, _ := fileModel(t, "[web](https://example.org)", Markdown)
	opened := ""
	m.opts.OpenLink = func(u string) tea.Cmd { return func() tea.Msg { opened = u; return nil } }
	m.opts.ConfirmLinks = true
	if cmd := m.activateLink(markdownview.Action{Kind: markdownview.IntentURL, Value: "https://example.org"}); cmd != nil || m.linkPrompt == nil {
		t.Fatal("missing prompt")
	}
	header := strings.Split(ansi.Strip(m.View().Content), "\n")[0]
	index := strings.Index(header, "✕")
	if index < 0 {
		t.Fatalf("browser prompt has no close glyph: %q", header)
	}
	x := ansi.StringWidth(header[:index])
	m.Update(tea.MouseClickMsg{X: x, Button: tea.MouseLeft})
	m.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	m.Update(tea.MouseReleaseMsg{X: x, Button: tea.MouseLeft})
	if m.linkPrompt != nil || opened != "" {
		t.Fatal("close must cancel the browser prompt without opening the URL")
	}
	m.activateLink(markdownview.Action{Kind: markdownview.IntentURL, Value: "https://example.org"})
	for _, msg := range []tea.Msg{tea.KeyPressMsg(tea.Key{Code: 'o', Mod: tea.ModCtrl, IsRepeat: true}), tea.KeyPressMsg(tea.Key{Text: "ctrl+o"}), tea.PasteStartMsg{}, tea.KeyPressMsg(tea.Key{Code: 'o', Mod: tea.ModCtrl}), tea.PasteEndMsg{}} {
		_, c := m.Update(msg)
		if c != nil || m.linkPrompt == nil || opened != "" {
			t.Fatalf("approved %#v", msg)
		}
	}
	m.notice = "Previous footer message"
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	if m.linkPrompt != nil || opened != "" || m.notice != "Previous footer message" {
		t.Fatalf("Esc changed the footer or opened the URL: %q, %q", m.notice, opened)
	}
	m.activateLink(markdownview.Action{Kind: markdownview.IntentURL, Value: "https://example.org"})
	m.width, m.height = 19, 6
	if c := key(m, 'o', tea.ModCtrl); c != nil {
		t.Fatal("approved hidden destination")
	}
	m.width, m.height = 80, 12
	c := key(m, 'o', tea.ModCtrl)
	if c == nil {
		t.Fatal("no deliberate approval")
	}
	c()
	if opened != "https://example.org" {
		t.Fatal(opened)
	}
	m.opts.OpenLink = nil
	m.activateLink(markdownview.Action{Kind: markdownview.IntentURL, Value: "https://example.org"})
	if !strings.Contains(m.notice, "seams.browser") {
		t.Fatal(m.notice)
	}
}
func TestFollowVisibleLocalLinksBeyondFirstBatchAndStandaloneRefusal(t *testing.T) {
	var text strings.Builder
	for i := range 100 {
		fmt.Fprintf(&text, "[file%d](file%d.md)\n", i, i)
	}
	m, _ := fileModel(t, text.String(), Markdown)
	applyWork(t, m, key(m, tea.KeyEnd, 0)) // this case reads the end
	calls := 0
	n := &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}, Probe: func(_ context.Context, ts []filelink.Target) map[filelink.Target]error {
		calls++
		if len(ts) > filelink.MaxTargets {
			t.Fatal("unbounded batch")
		}
		out := map[filelink.Target]error{}
		for _, v := range ts {
			out[v] = nil
		}
		return out
	}}
	m.opts.Navigation = n
	applyWork(t, m, m.work(false, true))
	if _, ok := m.admissions["file99.md"]; !ok {
		t.Fatal("visible tail link was not admitted")
	}
	act := markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "file99.md"}
	cmd := m.activateLink(act)
	if cmd == nil {
		t.Fatal("no open check")
	}
	if m.activateLink(act) != nil {
		t.Fatal("unbounded concurrent checks")
	}
	result := cmd()
	m.Update(result)
	if !strings.Contains(m.notice, "yoloctl TUI") {
		t.Fatal("standalone did not refuse", m.notice)
	}
	if calls < 2 {
		t.Fatal("opening failed to recheck")
	}
	opened := 0
	m.opts.OpenFile = func(filelink.Target) tea.Cmd { return func() tea.Msg { opened++; return nil } }
	cmd = m.activateLink(act)
	result = cmd()
	m.gen++
	_, next := m.Update(result)
	if next != nil || opened != 0 {
		t.Fatal("stale open activated")
	}
}
func TestFollowClickAndDragRemainSeparateOnRowZero(t *testing.T) {
	m, _ := fileModel(t, "[web](https://example.org)", Markdown)
	opened, copied := 0, 0
	m.opts.OpenLink = func(string) tea.Cmd { return func() tea.Msg { opened++; return nil } }
	m.opts.Copy = func(string) tea.Cmd { return func() tea.Msg { copied++; return nil } }
	applyWork(t, m, m.work(false, true))
	m.mouse(tea.MouseClickMsg(tea.Mouse{X: 0, Y: 0, Button: tea.MouseLeft}))
	cmd := m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: 0, Y: 0, Button: tea.MouseLeft}))
	if cmd == nil {
		t.Fatal("row zero link not clickable")
	}
	cmd()
	if opened != 1 {
		t.Fatal(opened)
	}
	m.mouse(tea.MouseClickMsg(tea.Mouse{X: 0, Y: 0, Button: tea.MouseLeft}))
	m.mouse(tea.MouseMotionMsg(tea.Mouse{X: 2, Y: 0, Button: tea.MouseLeft}))
	cmd = m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: 2, Y: 0, Button: tea.MouseLeft}))
	if cmd != nil {
		cmd()
	}
	if opened != 1 || copied != 1 {
		t.Fatal(opened, copied)
	}
	m.mouse(tea.MouseClickMsg(tea.Mouse{X: 0, Y: 0, Button: tea.MouseLeft}))
	m.gen++
	if c := m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: 0, Y: 0, Button: tea.MouseLeft})); c != nil {
		t.Fatal("stale geometry activated")
	}
}

func TestFollowAdmissionContinuesBeyondRefusedFirstBatch(t *testing.T) {
	var raw strings.Builder
	for i := range 100 {
		fmt.Fprintf(&raw, "[file%d](file%d.md)\n", i, i)
	}
	m, _ := fileModel(t, raw.String(), Markdown)
	calls := 0
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}, Probe: func(_ context.Context, targets []filelink.Target) map[filelink.Target]error {
		calls++
		if len(targets) > filelink.MaxTargets {
			t.Fatal("unbounded batch")
		}
		out := map[filelink.Target]error{}
		for _, target := range targets {
			out[target] = nil
			if strings.HasSuffix(target.Path, "file0.md") {
				out[target] = fmt.Errorf("unreadable")
			}
		}
		return out
	}}
	m.width, m.height = 80, 120
	m.gen++
	applyWork(t, m, m.work(false, true))
	if _, ok := m.admissions["file99.md"]; !ok || calls != 2 {
		t.Fatalf("later visible target starved: calls=%d admitted=%d", calls, len(m.admissions))
	}
	if _, ok := m.admissions["file0.md"]; ok {
		t.Fatal("unreadable admitted")
	}
}

func TestLocalAdmissionRelayoutReusesMermaidBudget(t *testing.T) {
	m, _ := fileModel(t, "[file](a.md)\n```mermaid\nflowchart TD\n A-->B\n```", Markdown)
	renderer := &fakeRenderer{}
	m.opts.Mermaid = renderer
	m.gen++ // changed render inputs after fileModel's initial plain-fence view
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}, Probe: func(_ context.Context, targets []filelink.Target) map[filelink.Target]error {
		out := map[filelink.Target]error{}
		for _, target := range targets {
			out[target] = nil
		}
		return out
	}}
	applyWork(t, m, m.work(false, true))
	if len(renderer.calls) != 1 {
		t.Fatalf("one refresh spent Mermaid budget %d times", len(renderer.calls))
	}
}

// A refresh shows one layout of its bytes with the admissions it ends with,
// whether or not its probe admitted a new target.
func TestFollowRefreshViewIsOneLayoutWithFinalAdmissions(t *testing.T) {
	m, _ := fileModel(t, "[file](a.md) [web](https://example.org)\n\n| A | B |\n| --- | --- |\n| [c](c.md) | d |\n\n```mermaid\nflowchart TD\n A-->B\n```\n", Markdown)
	m.opts.Mermaid = &fakeRenderer{}
	readable := false
	probes := 0
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}, Probe: func(_ context.Context, targets []filelink.Target) map[filelink.Target]error {
		probes++
		out := map[filelink.Target]error{}
		for _, target := range targets {
			out[target] = errors.New("unreadable")
			if readable {
				out[target] = nil
			}
		}
		return out
	}}
	oneLayout := func() *rendered {
		draw := drawing{renderer: m.opts.Mermaid, attempts: m.diagramAttempts, now: m.now}
		view := renderFileTables(m.raw, false, false, Markdown, m.width, m.method, m.theme, draw, nil, nil, picturesView{}, linkview.Policy(m.admissions, string(m.raw)))
		return view
	}
	local := func(destination string) bool {
		for _, row := range m.view.rows {
			for _, run := range row.Runs {
				if run.Act == (markdownview.Action{Kind: markdownview.IntentLocalFile, Value: destination}) {
					return true
				}
			}
		}
		return false
	}
	m.gen++
	applyWork(t, m, m.work(false, true))
	if probes != 1 || len(m.admissions) != 0 || local("a.md") || !reflect.DeepEqual(m.view, oneLayout()) {
		t.Fatalf("refused refresh: probes=%d admissions=%d", probes, len(m.admissions))
	}
	readable = true
	applyWork(t, m, key(m, 'r', 0))
	if probes != 2 || len(m.admissions) != 2 || !local("a.md") || !local("c.md") || !reflect.DeepEqual(m.view, oneLayout()) {
		t.Fatalf("admitting refresh: probes=%d admissions=%d", probes, len(m.admissions))
	}
}

// A destination that opening would refuse is refused instead of asked about.
func TestFollowRefusesAnInvisibleCharacterBeforeTheQuestion(t *testing.T) {
	m, _ := fileModel(t, "[web](https://example.org/\u202egnp.exe)", Markdown)
	opened := 0
	m.opts.OpenLink = func(string) tea.Cmd { opened++; return nil }
	m.opts.ConfirmLinks = true
	applyWork(t, m, m.work(false, true))
	var link markdownview.Action
	for _, row := range m.view.rows {
		for _, run := range row.Runs {
			if run.Act.Kind == markdownview.IntentURL {
				link = run.Act
			}
		}
	}
	if !strings.Contains(link.Value, "\u202e") {
		t.Fatalf("the page has no such link: %q", link.Value)
	}
	m.activateLink(link)
	if m.linkPrompt != nil || opened != 0 {
		t.Fatalf("asked about a refused link: %+v, opened %d", m.linkPrompt, opened)
	}
	if m.notice != "browser URL contains whitespace or invisible characters" {
		t.Fatalf("notice %q", m.notice)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "browser URL contains whitespace") {
		t.Fatalf("no refusal in\n%s", view)
	}
	m.activateLink(markdownview.Action{Kind: markdownview.IntentURL, Value: "https://example.org/plain"})
	if m.linkPrompt == nil {
		t.Fatal("an ordinary link no longer asks")
	}
}

func TestFollowSearchFindsFreshTieAcrossDeclaredWorkdirs(t *testing.T) {
	m, documentPath := fileModel(t, "[report](.hidden/report.md)", Markdown)
	c := filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"}
	doc := filelink.Context{Mode: "vm", Space: "dev", Root: "/p/a", Base: "/p/a/docs"}
	files := map[string]bool{"/p/a/.hidden/report.md": true}
	m.opts.Navigation = &filelink.Navigator{Context: doc}
	m.opts.FileSearch = &filelink.Search{
		Default: c, Document: &doc,
		Grants:   func(context.Context) ([]string, error) { return []string{"/p"}, nil },
		Workdirs: func(context.Context) ([]string, error) { return []string{"/p/a", "/p/b"}, nil },
		Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
			out := map[filelink.Target]error{}
			for _, target := range targets {
				if files[target.Path] {
					out[target] = nil
				} else {
					out[target] = errors.New("missing")
				}
			}
			return out, nil
		},
	}
	var opened []filelink.Target
	m.opts.OpenFile = func(target filelink.Target) tea.Cmd {
		return func() tea.Msg { opened = append(opened, target); return nil }
	}
	applyWork(t, m, m.work(false, true))
	files["/p/b/.hidden/report.md"] = true
	a := markdownview.Action{Kind: markdownview.IntentLocalFile, Value: ".hidden/report.md"}
	cmd := m.activateLink(a)
	if cmd == nil {
		t.Fatal("shared workdir file was not admitted")
	}
	_, _ = m.Update(cmd())
	if m.filePicker == nil || len(opened) != 0 {
		t.Fatal("fresh tie did not require a choice")
	}
	_, cmd = m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	applyWork(t, m, cmd)
	if m.filePicker == nil {
		t.Fatal("resize closed the chooser")
	}
	writeFixture(t, documentPath, []byte("[report](.hidden/report.md)\nnew content\n"))
	applyWork(t, m, m.work(true, false))
	if m.filePicker == nil {
		t.Fatal("live document edit closed the chooser")
	}
	m.View()
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	m.View()
	_, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if cmd == nil {
		t.Fatal("no choice check")
	}
	checked := cmd()
	writeFixture(t, documentPath, []byte("[report](.hidden/report.md)\nnew content\na second edit\n"))
	applyWork(t, m, m.work(true, false))
	_, cmd = m.Update(checked)
	if cmd == nil {
		t.Fatal("live document edit discarded the checked explicit choice")
	}
	cmd()
	if len(opened) != 1 || opened[0].Path != "/p/b/.hidden/report.md" || opened[0].Origin != filelink.WorkdirOrigin {
		t.Fatal(opened)
	}
}

func TestFollowClickInterruptedByLostSearchRootCanRefresh(t *testing.T) {
	for _, tc := range []struct {
		name, text, input string
		literal, picture  bool
	}{
		{name: "link", text: "[report](report.md)", input: "report.md"},
		{name: "command Show", text: "```yoloctl\nfollow report.md\n```", input: "report.md", literal: true},
		{name: "picture", text: "![chart](report.png)", input: "report.png", picture: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := fileModel(t, tc.text, Markdown)
			if tc.literal {
				m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
					line := "follow --space dev -- report.md"
					return markdownview.CommandCard{Line: line, Label: "▤ Show report.md", Chip: markdownview.Action{
						Kind: markdownview.IntentLocalFile, Value: tc.input, Extra: markdownview.ShowExtra(line, "/p/report.md"),
					}}, true
				}
			}
			var requested []PictureRequest
			if tc.picture {
				m.opts.PreviewImage = func(r PictureRequest) tea.Cmd { requested = append(requested, r); return nil }
			}
			c := filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"}
			grants := []string{"/p", "/q"}
			loseRoot := false
			m.opts.Navigation = &filelink.Navigator{Context: c}
			m.opts.FileSearch = &filelink.Search{
				Default: c, Document: &c,
				Grants: func(context.Context) ([]string, error) { return grants, nil },
				Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
					out := map[filelink.Target]error{}
					for _, target := range targets {
						switch target.Root {
						case "/p":
							out[target] = nil
						case "/q":
							if loseRoot {
								grants = grants[:1]
								return nil, filelink.ErrSearchRootUnavailable
							}
							out[target] = errors.New("missing")
						default:
							t.Fatal("unexpected target", target)
						}
					}
					return out, nil
				},
			}
			var opened []filelink.Target
			m.opts.OpenFile = func(target filelink.Target) tea.Cmd {
				return func() tea.Msg { opened = append(opened, target); return nil }
			}
			if tc.picture {
				_, cmd := m.Update(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
				applyWork(t, m, cmd)
			} else {
				applyWork(t, m, m.work(false, true))
			}
			activate := func() tea.Cmd {
				t.Helper()
				for _, row := range m.view.rows {
					for _, run := range row.Runs {
						if run.Act.Value != tc.input {
							continue
						}
						if tc.picture && run.Act.Kind == markdownview.IntentImage {
							return m.togglePicture(run.Act)
						}
						if !tc.picture && run.Act.Kind == markdownview.IntentLocalFile {
							return m.activateLink(run.Act)
						}
					}
				}
				t.Fatal("no admitted action")
				return nil
			}
			loseRoot = true
			cmd := activate()
			if cmd == nil {
				t.Fatal("initial file was not admitted")
			}
			_, _ = m.Update(cmd())
			if m.notice != "File unavailable. Press r to refresh links." || m.filePicker != nil || len(opened) != 0 || len(requested) != 0 {
				t.Fatalf("interrupted click: %q, picker %v, opened %v", m.notice, m.filePicker != nil, opened)
			}
			applyWork(t, m, key(m, 'r', 0))
			cmd = activate()
			if cmd == nil {
				t.Fatal("refresh did not admit surviving file")
			}
			_, cmd = m.Update(cmd())
			if cmd == nil {
				t.Fatal("no choice check")
			}
			_, cmd = m.Update(cmd())
			if tc.picture {
				if len(requested) != 1 || requested[0].Target.Path != "/p/"+tc.input || len(opened) != 0 {
					t.Fatalf("restored preview requests %v; opened %v", requested, opened)
				}
			} else {
				if cmd == nil {
					t.Fatal("no open command")
				}
				cmd()
				if len(opened) != 1 || opened[0].Path != "/p/"+tc.input {
					t.Fatal(opened)
				}
			}
		})
	}
}

func TestFollowSelectedFileCheckKeepsWorkdirRemedy(t *testing.T) {
	m, _ := fileModel(t, "[report](report.md)", Markdown)
	c := filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"}
	m.opts.Navigation = &filelink.Navigator{Context: c}
	m.opts.FileSearch = &filelink.Search{
		Default:  c,
		Grants:   func(context.Context) ([]string, error) { return []string{"/p"}, nil },
		Workdirs: func(context.Context) ([]string, error) { return []string{"/p/project"}, nil },
		Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
			results := map[filelink.Target]error{}
			for _, target := range targets {
				if target.Path == "/p/project/report.md" {
					results[target] = nil
				} else {
					results[target] = errors.New("missing")
				}
			}
			return results, nil
		},
		Verify: func(_ context.Context, target filelink.Target) error {
			if target.Origin != filelink.WorkdirOrigin {
				t.Fatal(target)
			}
			return filelink.WorkdirReadError{Box: "two", Space: "dev"}
		},
	}
	m.opts.OpenFile = func(filelink.Target) tea.Cmd { t.Fatal("opened after failed verification"); return nil }
	applyWork(t, m, m.work(false, true))
	cmd := m.activateLink(markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "report.md"})
	if cmd == nil {
		t.Fatal("no search")
	}
	_, cmd = m.Update(cmd())
	if cmd == nil {
		t.Fatal("no check")
	}
	_, _ = m.Update(cmd())
	const remedy = "Could not read the workdir for box two in space dev. Use follow with the full file path."
	if m.notice != remedy {
		t.Fatalf("notice %q, want %q", m.notice, remedy)
	}
}

// Outside the TUI no file can be opened, so a link that fits two files says
// so instead of asking which one.
func TestFollowOutsideTheTUIOffersNoChoiceOfFiles(t *testing.T) {
	m, _ := fileModel(t, "[report](report.md)", Markdown)
	c := filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"}
	m.opts.Navigation = &filelink.Navigator{Context: c}
	m.opts.FileSearch = &filelink.Search{
		Default:  c,
		Grants:   func(context.Context) ([]string, error) { return []string{"/p"}, nil },
		Workdirs: func(context.Context) ([]string, error) { return []string{"/p/a", "/p/b"}, nil },
		Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
			out := map[filelink.Target]error{}
			for _, target := range targets {
				if out[target] = nil; target.Path == "/p/report.md" {
					out[target] = errors.New("missing")
				}
			}
			return out, nil
		},
	}
	click := func() {
		t.Helper()
		m.notice = ""
		applyWork(t, m, m.work(false, true))
		cmd := m.activateLink(markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "report.md"})
		if cmd == nil {
			t.Fatal("the link was not admitted")
		}
		m.Update(cmd())
	}
	click()
	if m.filePicker != nil || m.opening || m.notice != "Open local files from the yoloctl TUI" {
		t.Fatalf("picker %v, opening %v, notice %q", m.filePicker != nil, m.opening, m.notice)
	}
	m.opts.OpenFile = func(filelink.Target) tea.Cmd { return nil }
	click()
	if m.filePicker == nil {
		t.Fatal("inside the TUI the choice is gone")
	}
}

func TestFollowPictureChoicePreservesOccurrence(t *testing.T) {
	const first = "# Summary\n\n![Flow](img/flow.png)\n\n"
	const second = "# Results\n\n![Flow](img/flow.png)\n"
	for _, tc := range []struct {
		name, source string
		edits        []string
		resize, keep bool
	}{
		{name: "remove first", source: first + second, edits: []string{second}},
		{name: "insert duplicate above", source: second, edits: []string{first + second}},
		{name: "remove reference", source: second, edits: []string{"# Results\n"}},
		{name: "remove then restore", source: first + second, edits: []string{second, first + second}},
		{name: "resize", source: first + second, resize: true, keep: true},
		{name: "unrelated edit", source: first + second, edits: []string{first + second + "\nMore results.\n"}, keep: true},
	} {
		for _, stage := range []string{"chooser", "selected check"} {
			t.Run(tc.name+"/"+stage, func(t *testing.T) {
				m, documentPath := fileModel(t, tc.source, Markdown)
				c := filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"}
				m.opts.Navigation = &filelink.Navigator{Context: c}
				m.opts.FileSearch = &filelink.Search{
					Default: c, Document: &c,
					Grants:   func(context.Context) ([]string, error) { return []string{"/p"}, nil },
					Workdirs: func(context.Context) ([]string, error) { return []string{"/p/a", "/p/b"}, nil },
					Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
						out := map[filelink.Target]error{}
						for _, target := range targets {
							if target.Path == "/p/a/img/flow.png" || target.Path == "/p/b/img/flow.png" {
								out[target] = nil
							} else {
								out[target] = errors.New("missing")
							}
						}
						return out, nil
					},
				}
				var asked []PictureRequest
				var opened []filelink.Target
				m.opts.PreviewImage = func(r PictureRequest) tea.Cmd { asked = append(asked, r); return nil }
				m.opts.OpenFile = func(target filelink.Target) tea.Cmd {
					opened = append(opened, target)
					return nil
				}
				_, cmd := m.Update(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
				applyWork(t, m, cmd)
				shows := drawnShows(m)
				if len(shows) == 0 {
					t.Fatal("no admitted picture")
				}
				cmd = m.togglePicture(shows[0])
				if cmd == nil {
					t.Fatal("no fresh search")
				}
				_, _ = m.Update(cmd())
				if m.filePicker == nil {
					t.Fatal("no chooser")
				}
				edit := func() {
					t.Helper()
					if tc.resize {
						_, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
						applyWork(t, m, cmd)
					}
					for _, source := range tc.edits {
						writeFixture(t, documentPath, []byte(source))
						applyWork(t, m, m.work(true, false))
					}
				}
				if stage == "chooser" {
					edit()
				}
				var checked tea.Msg
				if m.filePicker != nil {
					m.View()
					m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
					m.View()
					_, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
					if cmd != nil {
						checked = cmd()
					}
				}
				if stage == "selected check" {
					if checked == nil {
						t.Fatal("no selected check before edit")
					}
					edit()
				}
				if checked != nil {
					_, cmd = m.Update(checked)
					if cmd != nil {
						applyWork(t, m, cmd)
					}
				}
				if len(opened) != 0 {
					t.Fatalf("picture opened file tabs: %v", opened)
				}
				if tc.keep {
					if len(asked) != 1 || asked[0].Target.Path != "/p/b/img/flow.png" {
						t.Fatalf("preview of chosen file: %v", asked)
					}
					_, cmd := m.Update(PictureReadyMsg{Request: asked[0].Request, Generation: 1, Token: "chosen", ID: 7, Cols: 4, Rows: 2})
					if cmd != nil {
						applyWork(t, m, cmd)
					}
					if len(asked) != 1 || len(m.pics.view().shown) != 1 {
						t.Fatalf("chosen preview did not stay shown: requests %v", asked)
					}
				} else if len(asked) != 0 || len(m.pics.byKey) != 0 {
					t.Fatalf("ambiguous or removed reference requested a preview: %v", asked)
				}
			})
		}
	}
}

func TestFollowBareAddressMarkdownCharactersClick(t *testing.T) {
	for _, tc := range []struct{ text, shown, dest string }{
		{"[see https://en.wikipedia.org/wiki/Go_(programming_language)]", "[see https://en.wikipedia.org/wiki/Go_(programming_language)]", "https://en.wikipedia.org/wiki/Go_(programming_language)"},
		{`see "https://en.wikipedia.org/wiki/Go_(programming_language)" now`, `see "https://en.wikipedia.org/wiki/Go_(programming_language)" now`, "https://en.wikipedia.org/wiki/Go_(programming_language)"},
		{"[see https://example.org/a[1]/b]", "[see https://example.org/a[1]/b]", "https://example.org/a[1]/b"},
		{"[see https://example.org/~user/~x]", "[see https://example.org/~user/~x]", "https://example.org/~user/~x"},
		{`see "https://example.org/?a=1&amp;b=2" now`, `see "https://example.org/?a=1&amp;b=2" now`, "https://example.org/?a=1&amp;b=2"},
		{"see http://[::1]:8080/x now", "see http://[::1]:8080/x now", "http://[::1]:8080/x"},
		{"see https://example.org/a_", "see https://example.org/a_", "https://example.org/a_"},
		{"_https://example.org/a_", "https://example.org/a", "https://example.org/a"},
	} {
		m, _ := fileModel(t, tc.text, Markdown)
		var opened string
		m.opts.OpenLink = func(url string) tea.Cmd { return func() tea.Msg { opened = url; return nil } }
		applyWork(t, m, m.work(false, true))
		if shown := m.view.doc.Lines[0].Text; shown != tc.shown {
			t.Errorf("%q shows %q, want %q", tc.text, shown, tc.shown)
			continue
		}
		x := strings.Index(tc.shown, tc.dest) + len(tc.dest) - 1
		m.mouse(tea.MouseClickMsg(tea.Mouse{X: x, Y: 0, Button: tea.MouseLeft}))
		if cmd := m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: 0, Button: tea.MouseLeft})); cmd != nil {
			cmd()
		}
		if opened != tc.dest {
			t.Errorf("%q clicked %q, want %q", tc.text, opened, tc.dest)
		}
	}
}
