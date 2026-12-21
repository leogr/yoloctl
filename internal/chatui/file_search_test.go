package chatui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func chatFileSearchFixture(t *testing.T, text string) (*Model, map[string]bool, *[]filelink.Target) {
	t.Helper()
	m, _ := readyModel()
	files, opened := configureChatFileSearch(t, m)
	m.Update(IncomingMsg{Message: Message{ID: "a", Text: text}})
	m.View()
	return m, files, opened
}

func configureChatFileSearch(t *testing.T, m *Model) (map[string]bool, *[]filelink.Target) {
	t.Helper()
	t.Cleanup(m.CloseLinks)
	files := map[string]bool{"/p/a.md": true}
	probe := func(_ context.Context, targets []filelink.Target) map[filelink.Target]error {
		out := map[filelink.Target]error{}
		for _, target := range targets {
			if files[target.Path] {
				out[target] = nil
			} else {
				out[target] = errors.New("file missing")
			}
		}
		return out
	}
	c := filelink.Context{Mode: "vm", Space: "trial", Base: "/p", Root: "/p"}
	m.opts.Navigation = &filelink.Navigator{Context: c, Probe: probe}
	m.opts.FileSearch = &filelink.Search{Default: c,
		Grants: func(context.Context) ([]string, error) { return []string{"/p", "/shared"}, nil },
		Probe: func(ctx context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
			return probe(ctx, targets), nil
		},
	}
	var opened []filelink.Target
	m.opts.OpenFile = func(target filelink.Target) tea.Cmd {
		return func() tea.Msg { opened = append(opened, target); return nil }
	}
	return files, &opened
}

func observeChatFiles(t *testing.T, m *Model) {
	t.Helper()
	for cmd := m.settleFileLinks(); cmd != nil; cmd = m.settleFileLinks() {
		m.receiveFileLinks(cmd().(linkAdmissionMsg))
	}
	m.View()
}

func chatFileAction(m *Model, destination string) action {
	return action{Kind: markdownview.IntentLocalFile, Value: destination, Extra: messageKey(m.messages[0])}
}

func TestChatFileSearchChoosesFromFreshResults(t *testing.T) {
	m, files, opened := chatFileSearchFixture(t, "[file](a.md)")
	observeChatFiles(t, m)
	if err := m.SetDraft("preserve this draft"); err != nil {
		t.Fatal(err)
	}
	act := chatFileAction(m, "a.md")
	files["/shared/a.md"] = true
	drain(m, m.openFileLink(act))
	frame := ansi.Strip(m.View().Content)
	if m.overlay == nil || !strings.Contains(frame, "Choose a file") || !strings.Contains(frame, "▸ /p/a.md") ||
		strings.Index(frame, "/p/a.md") >= strings.Index(frame, "/shared/a.md") || len(*opened) != 0 {
		t.Fatalf("new tie did not require a choice: %v\n%s", *opened, frame)
	}
	m.overlayKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	m.View()
	delete(files, "/shared/a.md")
	drain(m, m.overlayKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})))
	if len(*opened) != 0 || m.overlay != nil || m.notice != refreshFileChoices {
		t.Fatalf("lost choice: opens %v, notice %q", *opened, m.notice)
	}
	drain(m, m.openFileLink(act))
	if len(*opened) != 1 || (*opened)[0].Path != "/p/a.md" || m.Draft() != "preserve this draft" {
		t.Fatalf("fresh search opened %v, draft %q", *opened, m.Draft())
	}
}

func TestChatFileSearchStandaloneAndStalePicker(t *testing.T) {
	const dest = ".yolo-team/tasks/improve-chat-relative-link-base/PLAN-r2.md"
	m, files, opened := chatFileSearchFixture(t, "[plan]("+dest+")")
	act := chatFileAction(m, dest)
	files["/p/"+dest] = true
	m.opts.StandaloneFiles = true
	observeChatFiles(t, m)
	for _, multiple := range []bool{false, true} {
		files["/shared/"+dest] = multiple
		drain(m, m.openFileLink(act))
		if m.overlay != nil || len(*opened) != 0 || m.notice != openFilesInTUI {
			t.Fatalf("standalone activation: opens %v, notice %q", *opened, m.notice)
		}
		m.hover = hoverKey{area: hitTranscript, msg: messageKey(m.messages[0]), act: act}
		if !strings.Contains(ansi.Strip(m.View().Content), openFilesInTUI) {
			t.Fatalf("standalone hover with multiple=%t did not give the full TUI remedy", multiple)
		}
	}
	m.opts.StandaloneFiles = false
	drain(m, m.openFileLink(act))
	if m.overlay == nil {
		t.Fatal("expected a picker")
	}
	m.messages[0].Text = "replaced"
	m.closeStaleFilePicker()
	if m.overlay != nil || len(*opened) != 0 {
		t.Fatal("stale picker survived")
	}
}

func TestChatFileSearchSharesPictureAndShowAdmission(t *testing.T) {
	text := "[notes](notes.md)\n\n![picture](notes.md)\n\n" + chatSteps
	m, files, opened := chatFileSearchFixture(t, text)
	files["/shared/notes.md"] = true
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		line := "follow --space trial -- /p/notes.md"
		return markdownview.CommandCard{Line: line, Label: "▤ Show notes.md", Chip: markdownview.Action{
			Kind: markdownview.IntentLocalFile, Value: "notes.md", Extra: markdownview.ShowExtra(line, "/p/notes.md"),
		}}, true
	}
	observeChatFiles(t, m)
	key, _ := m.fileMessage(messageKey(m.messages[0]))
	if got := m.fileSearches[key][filelink.Input{Value: "notes.md"}].Matches; len(got) != 1 || got[0].Root != "/shared" {
		t.Fatalf("ordinary link did not search the sibling: %+v", got)
	}
	if got := m.fileSearches[key][filelink.Input{Value: "notes.md", Literal: true}].Matches; len(got) != 1 || got[0].Root != "/shared" {
		t.Fatalf("literal card did not use shared search: %+v", got)
	}
	drain(m, m.openFileLink(chatFileAction(m, "notes.md")))
	if len(*opened) != 1 || (*opened)[0].Path != "/shared/notes.md" {
		t.Fatalf("ordinary link opened %v", *opened)
	}
}

func TestChatFileSearchMissRefreshesFromHoverAndKeepsTableQuote(t *testing.T) {
	const text = "| Name | Link |\n| --- | --- |\n| see | [file](later.md) |"
	m, files, opened := chatFileSearchFixture(t, text)
	observeChatFiles(t, m)
	var x, y int
	found := false
	for i, row := range m.lastTranscript {
		if i < m.scroll || i >= m.scroll+m.lastBodyHeight {
			continue
		}
		col := m.layout.transcriptX
		for _, run := range row.runs {
			if run.Act.Kind == actNone && run.Act.Value == "later.md" {
				x, y, found = col, m.layout.bodyTop+i-m.scroll, true
				break
			}
			col += m.widthMethod.StringWidth(run.Text)
		}
		if found {
			break
		}
	}
	if !found {
		t.Fatal("inert destination missing from table")
	}
	m.mouseMove(tea.Mouse{X: x, Y: y})
	if !strings.Contains(ansi.Strip(m.View().Content), "not found in: /p, /shared") {
		t.Fatal("miss hover did not name the roots")
	}
	drain(m, m.settleFileLinks())
	m.mouseMove(tea.Mouse{X: 0, Y: 0})
	files["/shared/later.md"] = true
	m.mouseMove(tea.Mouse{X: x, Y: y})
	observeChatFiles(t, m)
	if len(*opened) != 0 {
		t.Fatal("hover opened a file")
	}
	lines := m.body(&m.messages[0], 60).lines
	highlight(m, "a", 0, 0, len(lines)-1, len(lines[len(lines)-1].Text))
	m.quoteSelection()
	if m.Draft() != "> Name\tLink\n> see\tfile\n\n" {
		t.Fatalf("quoted table: %q (%s)", m.Draft(), m.notice)
	}
	drain(m, m.openFileLink(chatFileAction(m, "later.md")))
	if len(*opened) != 1 || (*opened)[0].Root != "/shared" {
		t.Fatalf("refreshed table link opened %v", *opened)
	}
}

func TestChatFileSearchPickerWrapsAndRequiresAChoiceGesture(t *testing.T) {
	m, files, opened := chatFileSearchFixture(t, "[file](a.md)")
	root := "/shared/" + strings.Repeat("資料/", 24) + "part\u202e"
	target := root + "/a.md"
	m.opts.FileSearch.Grants = func(context.Context) ([]string, error) { return []string{"/p", root}, nil }
	files[target] = true
	observeChatFiles(t, m)
	act := chatFileAction(m, "a.md")
	drain(m, m.openFileLink(act))
	m.Update(tea.WindowSizeMsg{Width: 42, Height: 20})
	frame := ansi.Strip(m.View().Content)
	if !strings.Contains(frame, markdownview.FormatMark) || strings.Contains(frame, "\u202e") {
		t.Fatalf("unmarked path formatting: %q", frame)
	}
	if cmd := m.overlayKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true})); cmd != nil {
		t.Fatal("repeat selected a file")
	}
	paste(m, "/p/a.md")
	if m.Draft() != "" || m.overlay == nil {
		t.Fatal("paste passed through or selected a file")
	}
	var continuations []hit
	for _, h := range m.hits {
		if h.area == hitOverlayRow && h.item == 1 {
			continuations = append(continuations, h)
		}
	}
	if len(continuations) < 2 {
		t.Fatal("picker did not map the wrapped rows")
	}
	h := continuations[1]
	m.mouseDown(tea.Mouse{X: h.x0, Y: h.y, Button: tea.MouseLeft})
	m.mouseMove(tea.Mouse{X: h.x0 + 1, Y: h.y})
	if cmd := m.mouseUp(tea.Mouse{X: h.x0, Y: h.y}); cmd != nil || m.overlay == nil {
		t.Fatal("drag selected a file")
	}
	m.overlayKey(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	if m.overlay != nil {
		t.Fatal("Esc left the file chooser open")
	}
	drain(m, m.openFileLink(act))
	m.View()
	m.mouseDown(tea.Mouse{X: h.x0, Y: h.y, Button: tea.MouseLeft})
	drain(m, m.mouseUp(tea.Mouse{X: h.x0, Y: h.y}))
	if len(*opened) != 1 || (*opened)[0].Path != target {
		t.Fatalf("wrapped continuation opened %+v", *opened)
	}
}

func TestChatFileSearchPickerIgnoresFragmentedPaste(t *testing.T) {
	m, files, opened := chatFileSearchFixture(t, "[file](a.md)")
	files["/shared/a.md"] = true
	observeChatFiles(t, m)
	drain(m, m.openFileLink(chatFileAction(m, "a.md")))
	m.View()
	m.Update(tea.PasteStartMsg{})
	drain(m, press(m, tea.KeyEnter, 0))
	m.Update(tea.PasteEndMsg{})
	if m.overlay == nil || len(*opened) != 0 {
		t.Fatalf("fragmented paste selected a file: %v", *opened)
	}
	drain(m, press(m, tea.KeyEnter, 0))
	if len(*opened) != 1 || (*opened)[0].Path != "/p/a.md" {
		t.Fatalf("deliberate Enter opened %v", *opened)
	}
}

func TestChatFileSearchRebuildsCurrentAndRetainedLinksAtRollover(t *testing.T) {
	m, _, opened := chatFileSearchFixture(t, "[file](a.md)")
	observeChatFiles(t, m)
	m.switchTo("#other")
	_, cmd := m.Update(IncomingMsg{Message: Message{Channel: "#other", ID: "elsewhere", Text: "[file](a.md)"}})
	drain(m, cmd)
	observeChatFiles(t, m)
	m.switchTo("")
	m.opts.HistoryWindowMessages = 8
	for i := 1; i <= maxMessages*2; i++ {
		_, cmd := m.Update(IncomingMsg{Message: Message{ID: strconv.Itoa(i), Text: "[file](a.md)"}})
		drain(m, cmd)
		observeChatFiles(t, m)
	}
	for _, channel := range []string{"", "#other"} {
		m.switchTo(channel)
		m.View()
		observeChatFiles(t, m)
		var active int
		openedBefore := len(*opened)
		for _, row := range m.lastTranscript[m.scroll:min(m.scroll+m.lastBodyHeight, len(m.lastTranscript))] {
			for _, run := range row.runs {
				if run.Act.Kind == markdownview.IntentLocalFile && run.Act.Value == "a.md" {
					active++
					drain(m, m.openFileLink(run.Act))
					break
				}
			}
		}
		if active == 0 || channel == "" && active < 2 || len(*opened)-openedBefore != active {
			t.Errorf("channel %q: active=%d opened=%d", m.name, active, len(*opened)-openedBefore)
		}
	}
}

func TestChatFileSearchPickerKeepsReaderDiagnostic(t *testing.T) {
	for _, tc := range []struct {
		readerErr error
		want      string
	}{
		{errors.New("VM reader failed. Run yoloctl space start trial --update-controller"), "VM reader failed. Run yoloctl space start trial --update-controller"},
		{filelink.ErrSearchRootUnavailable, refreshFileChoices},
	} {
		t.Run(tc.want, func(t *testing.T) {
			m, files, opened := chatFileSearchFixture(t, "[file](a.md)")
			files["/shared/a.md"] = true
			observeChatFiles(t, m)
			drain(m, m.openFileLink(chatFileAction(m, "a.md")))
			m.View()
			m.opts.FileSearch.Probe = func(context.Context, []filelink.Target) (map[filelink.Target]error, error) {
				return nil, tc.readerErr
			}
			drain(m, press(m, tea.KeyEnter, 0))
			if m.overlay != nil || m.notice != tc.want || len(*opened) != 0 {
				t.Fatalf("selected path: opened %v, notice %q", *opened, m.notice)
			}
		})
	}
}

func TestChatFileSearchPickerPagesAndMarksVisibleSelection(t *testing.T) {
	m, files, opened := chatFileSearchFixture(t, "[file](a.md)")
	root := "/p/" + strings.Repeat("x/", 80) + "path-end"
	longPath := root + "/a.md"
	m.opts.FileSearch.Grants = func(context.Context) ([]string, error) { return []string{"/p", root}, nil }
	files[longPath] = true
	observeChatFiles(t, m)
	drain(m, m.openFileLink(chatFileAction(m, "a.md")))

	for _, height := range []int{7, 9, 10} {
		m.Update(tea.WindowSizeMsg{Width: 80, Height: height})
		frame := ansi.Strip(m.View().Content)
		if strings.Contains(frame, "▸ /p/a.md") {
			continue
		}
		if !strings.Contains(frame, "Resize to choose") || strings.Contains(frame, "Enter open") {
			t.Fatalf("height %d has neither a marked choice nor the resize remedy:\n%s", height, frame)
		}
		drain(m, press(m, tea.KeyEnter, 0))
		if len(*opened) != 0 || m.overlay == nil {
			t.Fatal("Enter chose a file without room for rows")
		}
	}

	m.Update(tea.WindowSizeMsg{Width: 42, Height: 12})
	m.View()
	drain(m, press(m, tea.KeyPgDown, 0))
	m.View()
	drain(m, press(m, tea.KeyEnter, 0))
	if m.overlay == nil || len(*opened) != 0 {
		t.Fatalf("Enter chose an off-screen file: %v", *opened)
	}
	drain(m, press(m, tea.KeyDown, 0))
	frame := ansi.Strip(m.View().Content)
	for i := 0; i < 4 && !strings.Contains(frame, "path-end"); i++ {
		drain(m, press(m, tea.KeyPgDown, 0))
		frame = ansi.Strip(m.View().Content)
	}
	if !strings.Contains(frame, "path-end") || !strings.Contains(frame, "▸ ") {
		t.Fatalf("paging did not reveal the tail with a selection mark:\n%s", frame)
	}
	drain(m, press(m, tea.KeyEnter, 0))
	if len(*opened) != 1 || (*opened)[0].Path != longPath {
		t.Fatalf("Enter from the marked continuation opened %v", *opened)
	}
}

func TestChatFileSearchRefreshesTypedShowAndMarkdownMisses(t *testing.T) {
	const input = "README.md#part"
	for _, literalFirst := range []bool{true, false} {
		t.Run(strconv.FormatBool(literalFirst), func(t *testing.T) {
			line := "follow " + input
			fence := "```yoloctl\n" + line + "\n```"
			text := "[doc](" + input + ")\n\n" + fence
			if !literalFirst {
				text = fence + "\n\n[doc](" + input + ")"
			}
			m, files, opened := chatFileSearchFixture(t, text)
			m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
				if f.Line != line || len(f.Argv) != 2 || f.Argv[1] != input {
					t.Fatalf("wrong command fence: %+v", f)
				}
				return markdownview.CommandCard{Line: line, Label: "▤ Show README.md", Chip: markdownview.Action{
					Kind: markdownview.IntentLocalFile, Value: input, Extra: markdownview.ShowExtra(line, input),
				}}, true
			}
			m.clearFileAdmissions()
			observeChatFiles(t, m)
			key, _ := m.fileMessage(messageKey(m.messages[0]))
			cell := func(literal bool) (int, int, action) {
				t.Helper()
				for i, row := range m.lastTranscript {
					if i < m.scroll || i >= m.scroll+m.lastBodyHeight {
						continue
					}
					col := m.layout.transcriptX
					for _, run := range row.runs {
						if run.Act.Value == input && markdownview.IsShowExtra(run.Act.Extra) == literal {
							return col, m.layout.bodyTop + i - m.scroll, run.Act
						}
						col += m.widthMethod.StringWidth(run.Text)
					}
				}
				t.Fatal("missing visible action", literal)
				return 0, 0, action{}
			}
			for i, literal := range []bool{literalFirst, !literalFirst} {
				path := "/shared/README.md"
				if literal {
					path += "#part"
				}
				files[path] = true
				x, y, _ := cell(literal)
				m.mouseMove(tea.Mouse{X: 0, Y: 0})
				m.mouseMove(tea.Mouse{X: x, Y: y})
				if !strings.Contains(ansi.Strip(m.View().Content), "not found in:") {
					t.Fatalf("no hint for literal=%v", literal)
				}
				observeChatFiles(t, m)
				_, _, act := cell(literal)
				if act.Kind != markdownview.IntentLocalFile {
					t.Fatalf("refreshed input still inert: %+v", act)
				}
				if i == 0 && len(m.fileSearches[key][filelink.Input{Value: input, Literal: !literal}].Matches) != 0 {
					t.Fatal("refresh admitted the other input")
				}
				drain(m, m.openFileLink(act))
				if len(*opened) != i+1 || (*opened)[i].Path != path {
					t.Fatalf("opened %+v, want %s", *opened, path)
				}
			}
		})
	}
}

func TestChatShowHoverDistinguishesGrantRefusalFromLookupFailure(t *testing.T) {
	const input = "../outside.md"
	const remedy = "the file is outside the space's shared folders. Use follow with a file inside a shared folder."
	const retry = "Could not check the shared folders. Move the pointer away and back to retry."
	for _, tc := range []struct {
		name     string
		grantErr error
		want     string
	}{
		{"uncovered", nil, remedy},
		{"failed lookup", errors.New("fixture grant lookup failed"), retry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := "follow " + input
			m, _, opened := chatFileSearchFixture(t, "```yoloctl\n"+line+"\n```")
			m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
				if f.Line != line {
					t.Fatal(f)
				}
				return markdownview.CommandCard{Line: line, Label: "▤ Show outside.md", Chip: markdownview.Action{
					Kind: markdownview.IntentLocalFile, Value: input, Extra: markdownview.ShowExtra(line, input),
				}}, true
			}
			m.opts.FileSearch.Grants = func(context.Context) ([]string, error) { return []string{"/p"}, tc.grantErr }
			probes := 0
			m.opts.FileSearch.Probe = func(context.Context, []filelink.Target) (map[filelink.Target]error, error) {
				probes++
				return nil, errors.New("unexpected probe")
			}
			m.clearFileAdmissions()
			observeChatFiles(t, m)
			found := false
			for i, row := range m.lastTranscript {
				if i < m.scroll || i >= m.scroll+m.lastBodyHeight {
					continue
				}
				col := m.layout.transcriptX
				for _, run := range row.runs {
					if run.Act.Kind == actNone && run.Act.Value == input && markdownview.IsShowExtra(run.Act.Extra) {
						m.mouseMove(tea.Mouse{X: col, Y: m.layout.bodyTop + i - m.scroll})
						found = true
						break
					}
					col += m.widthMethod.StringWidth(run.Text)
				}
				if found {
					break
				}
			}
			if !found || m.hover.area != hitTranscript {
				t.Fatal("missing inert Show hover")
			}
			if got := m.fileSearchHint(m.fileHoverResult(m.hover)); got != tc.want {
				t.Fatalf("hover = %q, want %q", got, tc.want)
			}
			frame := ansi.Strip(m.View().Content)
			if !strings.Contains(frame, strings.Split(tc.want, ".")[0]) {
				t.Fatalf("hover not displayed: %s", frame)
			}
			observeChatFiles(t, m)
			drain(m, m.openFileLink(m.hover.act))
			if probes != 0 || len(*opened) != 0 {
				t.Fatal("nonadmitted Show read or opened a file", probes, *opened)
			}
		})
	}
}

func TestChatIncompleteSearchAfterGrantLossCanRefresh(t *testing.T) {
	const input = "report.md"
	const retry = "Could not check the shared folders. Move the pointer away and back to retry."
	for _, show := range []bool{false, true} {
		t.Run(strconv.FormatBool(show), func(t *testing.T) {
			text := "[report](" + input + ")"
			if show {
				text = "```yoloctl\nfollow " + input + "\n```"
			}
			m, _, opened := chatFileSearchFixture(t, text)
			if show {
				m.opts.Commands = func(f markdownview.CommandFence) (markdownview.CommandCard, bool) {
					return markdownview.CommandCard{Line: f.Line, Label: "▤ Show report.md", Chip: markdownview.Action{
						Kind: markdownview.IntentLocalFile, Value: input, Extra: markdownview.ShowExtra(f.Line, input),
					}}, true
				}
			}
			grants := []string{"/p", "/q"}
			m.opts.FileSearch.Grants = func(context.Context) ([]string, error) { return grants, nil }
			m.opts.FileSearch.Probe = func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
				out := map[filelink.Target]error{}
				for _, target := range targets {
					switch target.Root {
					case "/p":
						out[target] = nil
					case "/q":
						return nil, filelink.ErrSearchRootUnavailable
					default:
						t.Fatal("unexpected target", target)
					}
				}
				return out, nil
			}
			m.clearFileAdmissions()
			observeChatFiles(t, m)
			var x, y int
			find := func() action {
				t.Helper()
				for i, row := range m.lastTranscript {
					if i < m.scroll || i >= m.scroll+m.lastBodyHeight {
						continue
					}
					col := m.layout.transcriptX
					for _, run := range row.runs {
						if run.Act.Value == input && markdownview.IsShowExtra(run.Act.Extra) == show {
							x, y = col, m.layout.bodyTop+i-m.scroll
							return run.Act
						}
						col += m.widthMethod.StringWidth(run.Text)
					}
				}
				t.Fatal("missing visible action")
				return action{}
			}
			if act := find(); act.Kind != actNone {
				t.Fatal("incomplete search admitted partial hit", act)
			}
			m.mouseMove(tea.Mouse{X: x, Y: y})
			if got := m.fileSearchHint(m.fileHoverResult(m.hover)); got != retry {
				t.Fatalf("hover = %q, want %q", got, retry)
			}
			if len(*opened) != 0 {
				t.Fatal("partial result opened")
			}
			grants = grants[:1]
			m.mouseMove(tea.Mouse{X: 0, Y: 0})
			m.mouseMove(tea.Mouse{X: x, Y: y})
			observeChatFiles(t, m)
			act := find()
			if act.Kind != markdownview.IntentLocalFile {
				t.Fatal("refresh did not admit surviving file")
			}
			drain(m, m.openFileLink(act))
			if len(*opened) != 1 || (*opened)[0].Path != "/p/report.md" {
				t.Fatal(*opened)
			}
		})
	}
}

func TestChatClickInterruptedByLostSearchRootCanRefresh(t *testing.T) {
	for _, tc := range []struct {
		name, text, input string
		literal, picture  bool
	}{
		{name: "link", text: "[report](report.md)", input: "report.md"},
		{name: "command Show", text: "```yoloctl\nfollow report.md\n```", input: "report.md", literal: true},
		{name: "picture", text: "![chart](report.png)", input: "report.png", picture: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.input
			var m *Model
			var requests []PreviewRequest
			if tc.picture {
				m, _, _ = imageModel(t)
				m.opts.PreviewImage = func(r PreviewRequest) tea.Cmd { requests = append(requests, r); return nil }
				m.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
				m.Update(PreviewCapabilityMsg{Supported: true, Generation: 1, MaxCols: 60, MaxRows: 12})
			} else {
				m, _ = readyModel()
			}
			files, opened := configureChatFileSearch(t, m)
			msg := Message{ID: "4f0e1b2a-3c4d-4e5f-8a9b-0c1d2e3f4a5b", Channel: "#space", Account: "mother", Nick: "mother", Text: tc.text}
			m.Update(IncomingMsg{Message: msg})
			if tc.literal {
				m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
					line := "follow --space trial -- report.md"
					return markdownview.CommandCard{Line: line, Label: "▤ Show report.md", Chip: markdownview.Action{
						Kind: markdownview.IntentLocalFile, Value: input, Extra: markdownview.ShowExtra(line, "/p/report.md"),
					}}, true
				}
			}
			m.clearFileAdmissions()
			m.View()
			files["/p/"+input] = true
			grants := []string{"/p", "/q"}
			loseRoot := false
			m.opts.FileSearch.Grants = func(context.Context) ([]string, error) { return grants, nil }
			m.opts.FileSearch.Probe = func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
				out := map[filelink.Target]error{}
				for _, target := range targets {
					if target.Root == "/q" && loseRoot {
						grants = grants[:1]
						return nil, filelink.ErrSearchRootUnavailable
					}
					if files[target.Path] {
						out[target] = nil
					} else {
						out[target] = errors.New("missing")
					}
				}
				return out, nil
			}
			observeChatFiles(t, m)
			click := func() {
				t.Helper()
				for _, row := range m.lastTranscript {
					for _, run := range row.runs {
						if tc.picture && run.Act == chipAction(m.messages[0].ID, 0) ||
							!tc.picture && run.Act.Kind == markdownview.IntentLocalFile && run.Act.Value == input {
							drain(m, m.activate(run.Act))
							return
						}
					}
				}
				t.Fatal("no admitted action")
			}
			loseRoot = true
			click()
			const retry = "Could not check the shared folders. Move the pointer away and back to retry."
			if m.notice != retry || m.overlay != nil || len(*opened) != 0 || len(requests) != 0 {
				t.Fatalf("interrupted click: %q, picker %v, opened %v", m.notice, m.overlay != nil, *opened)
			}
			key, _ := m.fileMessage(messageKey(m.messages[0]))
			if got := m.fileSearches[key][filelink.Input{Value: input, Literal: tc.literal}]; len(got.Matches) != 0 || !errors.Is(got.Err, filelink.ErrSearchRootUnavailable) {
				t.Fatal(got)
			}
			m.View()
			if tc.picture {
				// Quote the pending caption, using the original reference even
				// after the fresh Show lookup lost a root.
				lines := m.body(&m.messages[0], 80).lines
				highlight(m, m.messages[0].ID, 0, 0, 0, len(lines[0].Text))
				m.quoteSelection()
				if m.Draft() != "> "+tc.text+"\n\n" || len(requests) != 0 || len(*opened) != 0 {
					t.Fatalf("pending picture Quote: %q, notice %q", m.Draft(), m.notice)
				}
				if err := m.SetDraft(""); err != nil {
					t.Fatal(err)
				}
				m.View()
			}
			found := false
			for i, row := range m.lastTranscript {
				if i < m.scroll || i >= m.scroll+m.lastBodyHeight {
					continue
				}
				col := m.layout.transcriptX
				for _, run := range row.runs {
					if run.Act.Kind == actNone && run.Act.Value == input {
						m.mouseMove(tea.Mouse{X: 0, Y: 0})
						m.mouseMove(tea.Mouse{X: col, Y: m.layout.bodyTop + i - m.scroll})
						found = true
						break
					}
					col += m.widthMethod.StringWidth(run.Text)
				}
				if found {
					break
				}
			}
			if !found {
				t.Fatal("missing inert link for retry")
			}
			if m.refreshFile == nil {
				t.Fatal("pointer re-entry did not request a fresh search")
			}
			observeChatFiles(t, m)
			click()
			if tc.picture {
				if len(requests) != 1 || requests[0].Target.Path != "/p/"+input || len(*opened) != 0 {
					t.Fatalf("restored preview requests %v; opened %v", requests, *opened)
				}
				m.Update(PreviewReadyMsg{Request: requests[0].Request, Generation: 1, Token: "restored", ID: 7, Cols: 4, Rows: 2})
				if !m.previewShown(&m.messages[0]) {
					t.Fatal("restored preview was not shown")
				}
			} else if len(*opened) != 1 || (*opened)[0].Path != "/p/"+input {
				t.Fatal(*opened)
			}
		})
	}
}

func TestChatWorkdirInventoryRefusalNamesTheRemedy(t *testing.T) {
	m, _, opened := chatFileSearchFixture(t, "[file](a.md)")
	const remedy = "Could not read the workdir for box two in space trial. Use follow with the full file path."
	m.opts.FileSearch.Workdirs = func(context.Context) ([]string, error) {
		return nil, filelink.WorkdirReadError{Box: "two", Space: "trial"}
	}
	observeChatFiles(t, m)
	x, y := screenCell(t, m, "file")
	m.mouseMove(tea.Mouse{X: x, Y: y})
	if got := m.fileSearchHint(m.fileHoverResult(m.hover)); got != remedy {
		t.Fatalf("hint %q, want %q", got, remedy)
	}
	if len(*opened) != 0 {
		t.Fatal(*opened)
	}
}
