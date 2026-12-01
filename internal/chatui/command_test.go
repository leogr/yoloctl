package chatui

import (
	"context"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
)

const chatSteps = "Next step:\n\n```yoloctl\nfollow -- /p/notes.md\n```\n"

// commandChatModel is a chat for space trial with one message holding a
// command fence whose card pins the space and offers Show for /p/notes.md.
func commandChatModel(t *testing.T) (*Model, *[]Outgoing, *[]filelink.Target) {
	t.Helper()
	m, sends := readyModel()
	t.Cleanup(m.CloseLinks)
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		line := "follow --space trial -- /p/notes.md"
		return markdownview.CommandCard{Line: line, Label: "▤ Show notes.md", Chip: markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "notes.md", Extra: markdownview.ShowExtra(line, "/p/notes.md")}}, true
	}
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "vm", Space: "trial", Base: "/p", Root: "/p"}, Probe: func(_ context.Context, ts []filelink.Target) map[filelink.Target]error {
		out := map[filelink.Target]error{}
		for _, t := range ts {
			out[t] = nil
		}
		return out
	}}
	var opened []filelink.Target
	m.opts.OpenFile = func(t filelink.Target) tea.Cmd { return func() tea.Msg { opened = append(opened, t); return nil } }
	var copied []string
	m.opts.Copy = func(s string) tea.Cmd { copied = append(copied, s); return nil }
	m.Update(IncomingMsg{Message: Message{ID: "a", Text: chatSteps}})
	m.View()
	if cmd := m.settleFileLinks(); cmd != nil {
		m.receiveFileLinks(cmd().(linkAdmissionMsg))
	}
	m.View()
	t.Cleanup(func() { _ = copied })
	return m, sends, &opened
}

func drain(m *Model, cmd tea.Cmd) {
	for cmd != nil {
		msg := cmd()
		if msg == nil {
			return
		}
		if checked, ok := msg.(fileOpenedMsg); ok {
			cmd = m.checkedFile(checked)
			continue
		}
		_, cmd = m.Update(msg)
	}
}

func TestChatShowChipOpensTheFileAndNamesIt(t *testing.T) {
	m, _, opened := commandChatModel(t)
	var chip action
	var shown bool
	for _, row := range m.buildTranscript(m.layout.transcriptWidth) {
		for _, run := range row.runs {
			if _, hint := chipHint(run.Act); run.Act.Kind == markdownview.IntentLocalFile && hint != "" {
				chip = run.Act
			}
			if strings.Contains(run.Text, "follow --space trial -- /p/notes.md") {
				shown = true
			}
		}
	}
	if chip.Value != "notes.md" || !shown {
		t.Fatalf("chip %+v shown %v", chip, shown)
	}
	if key, hint := chipHint(chip); key != messageKey(m.messages[0]) || hint != markdownview.ShowExtra("follow --space trial -- /p/notes.md", "/p/notes.md") {
		t.Fatalf("stamp %q %q", key, hint)
	}
	drain(m, m.openFileLink(chip))
	if len(*opened) != 1 || (*opened)[0].Path != "/p/notes.md" {
		t.Fatalf("click opened %+v", *opened)
	}
}

// From the keyboard: Show is one of the selected message's actions, and
// its hint names the file and the command; typing in the input never
// activates it.
func TestChatShowChipFromTheKeyboard(t *testing.T) {
	m, sends, opened := commandChatModel(t)
	if err := m.SetDraft("follow -- /p/notes.md"); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(*opened) != 0 || len(*sends) != 1 {
		t.Fatalf("Enter in the input: opened %d, sent %d", len(*opened), len(*sends))
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModAlt}))
	actions := m.messageActions()
	i := -1
	for k, a := range actions {
		if a.id == "show:notes.md" && a.label == "▤ Show notes.md" {
			i = k
		}
	}
	if i < 0 || m.selectedMessage() == nil {
		t.Fatalf("no Show action in %+v", actions)
	}
	m.actionIndex = i
	if !strings.Contains(squeezed(m.View().Content), squeezed("▤ follow --space trial -- /p/notes.md · opens /p/notes.md")) {
		t.Fatal("the focused Show action names no file and command")
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	drain(m, cmd)
	if len(*opened) != 1 || (*opened)[0].Path != "/p/notes.md" {
		t.Fatalf("Enter opened %+v", *opened)
	}
}

// Copy code copies the command as typed, like the card's button.
func TestChatCopyCodeCopiesThePinnedCommand(t *testing.T) {
	m, _, _ := commandChatModel(t)
	var copied string
	m.opts.Copy = func(s string) tea.Cmd { copied = s; return nil }
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModAlt}))
	m.runAction("code")
	if copied != "follow --space trial -- /p/notes.md" {
		t.Fatalf("copied %q", copied)
	}
}

// An ordinary file link keeps its own hint.
func TestChatFileLinkHintIsUnchanged(t *testing.T) {
	if _, hint := chipHint(action{Kind: markdownview.IntentLocalFile, Value: "a.md", Extra: stampFileAction("server:a", "")}); hint != "" {
		t.Fatal("a link read as a chip")
	}
}

var sgrCodes = regexp.MustCompile("\x1b\\[[0-9;:]*m")

// squeezed is painted text without escapes or spaces: wrapped rows read as
// one.
func squeezed(s string) string {
	return strings.Join(strings.Fields(sgrCodes.ReplaceAllString(s, "")), "")
}

// The chip's file and whole command are readable on keyboard focus and on
// hover at every width from 20 to 120, down to the last argument; a held
// Enter shows the file once.
func TestChatChipDetailIsNeverCut(t *testing.T) {
	want := squeezed("▤ follow --space trial -- /p/notes.md · opens /p/notes.md")
	for width := 20; width <= 120; width++ {
		for _, hover := range []bool{false, true} {
			m, _, _ := commandChatModel(t)
			m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
			m.View()
			if hover {
				var chip action
				for _, row := range m.buildTranscript(m.layout.transcriptWidth) {
					for _, run := range row.runs {
						if _, hint := chipHint(run.Act); hint != "" {
							chip = run.Act
						}
					}
				}
				m.hover = hoverKey{area: hitTranscript, act: chip}
			} else {
				m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModAlt}))
				for i, a := range m.messageActions() {
					if strings.HasPrefix(a.id, "show:") {
						m.actionIndex = i
					}
				}
			}
			view := m.View().Content
			if !strings.Contains(squeezed(view), want) {
				t.Fatalf("width %d hover %v: %q", width, hover, sgrCodes.ReplaceAllString(view, ""))
			}
		}
	}
}

func TestChatHeldEnterShowsOnce(t *testing.T) {
	m, _, opened := commandChatModel(t)
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModAlt}))
	for i, a := range m.messageActions() {
		if strings.HasPrefix(a.id, "show:") {
			m.actionIndex = i
		}
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	drain(m, cmd)
	_, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	drain(m, cmd)
	if len(*opened) != 1 {
		t.Fatalf("held Enter opened %d", len(*opened))
	}
}

// A fence the raw parser refuses gets no card, also when a trailing question
// makes chat parse its cleaned context.
func TestChatChoicesKeepARefusedFenceAsCode(t *testing.T) {
	m, _, _ := commandChatModel(t)
	m.Update(IncomingMsg{Message: Message{ID: "b", Text: "```yoloctl\nfollow\x07 -- /p/notes.md\n```\n\n```choices\nGo on?\n- yes\n```\n"}})
	for _, dl := range m.body(&m.messages[1], 60).lines {
		if dl.Command {
			t.Fatalf("a card for a refused fence: %q", dl.Text)
		}
	}
}

// A click on the detail rows does nothing: the keyboard focus and the draft
// stay, and the next Enter does not send it.
func TestChatChipDetailIsNotAClickTarget(t *testing.T) {
	m, sends, opened := commandChatModel(t)
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 16})
	if err := m.SetDraft("weekly update"); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModAlt}))
	for i, a := range m.messageActions() {
		if strings.HasPrefix(a.id, "show:") {
			m.actionIndex = i
		}
	}
	m.View()
	var rows []int
	for _, h := range m.hits {
		if h.area == hitDetail {
			for y := h.y; y < max(h.y1, h.y+1); y++ {
				rows = append(rows, y)
			}
		}
	}
	if len(rows) == 0 {
		t.Fatal("no detail rows")
	}
	for _, y := range rows {
		m.Update(tea.MouseClickMsg(tea.Mouse{X: 3, Y: y, Button: tea.MouseLeft}))
		m.Update(tea.MouseReleaseMsg(tea.Mouse{X: 3, Y: y, Button: tea.MouseLeft}))
	}
	if m.focus != focusMessages || m.Draft() != "weekly update" || len(*sends) != 0 || len(*opened) != 0 {
		t.Fatalf("focus %v draft %q sends %d opened %d", m.focus, m.Draft(), len(*sends), len(*opened))
	}
}

// A hovered chip names the file a click there would open, even while
// another chip's action is focused.
func TestChatHoverNamesTheHoveredChip(t *testing.T) {
	m, _, _ := commandChatModel(t)
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModAlt}))
	for i, a := range m.messageActions() {
		if strings.HasPrefix(a.id, "show:") {
			m.actionIndex = i
		}
	}
	other := action{Kind: markdownview.IntentLocalFile, Value: "other.md", Extra: stampFileAction(messageKey(m.messages[0]), markdownview.ShowExtra("follow -- /p/other.md", "/p/other.md"))}
	m.hover = hoverKey{area: hitTranscript, act: other}
	if detail, _ := m.chipDetail(); !strings.Contains(detail, "/p/other.md") {
		t.Fatalf("detail %q", detail)
	}
}

func TestChatChipDetailKeepsTheCommandAtShortHeight(t *testing.T) {
	name := strings.Repeat("release-", 16) + "rel" + "END.md"
	line := "follow --space trial -- /p/" + name
	m, _, _ := commandChatModel(t)
	m.opts.Commands = func(markdownview.CommandFence) (markdownview.CommandCard, bool) {
		return markdownview.CommandCard{Line: line, Label: "▤ Show " + name, Chip: markdownview.Action{Kind: markdownview.IntentLocalFile, Value: "notes.md", Extra: markdownview.ShowExtra(line, "/p/"+name)}}, true
	}
	m.bodyCache = map[string]cachedBody{}
	m.Update(tea.WindowSizeMsg{Width: 20, Height: 12})
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModAlt}))
	for i, a := range m.messageActions() {
		if strings.HasPrefix(a.id, "show:") {
			m.actionIndex = i
		}
	}
	v := squeezed(m.View().Content)
	if !strings.Contains(v, squeezed("▤ "+line)) { // ends with END.md
		t.Fatalf("%q", sgrCodes.ReplaceAllString(m.View().Content, ""))
	}
	if strings.Contains(v, "opens") { // never a half-shown file
		t.Fatalf("a cut file part: %q", sgrCodes.ReplaceAllString(m.View().Content, ""))
	}
}

// The hint never covers the input: with a two-row hint shown, what is typed
// stays visible.
func TestChatChipDetailNeverCoversTheInput(t *testing.T) {
	for _, hover := range []bool{true, false} {
		m, _, _ := commandChatModel(t)
		m.Update(tea.WindowSizeMsg{Width: 40, Height: 24})
		m.View()
		if hover {
			for _, row := range m.buildTranscript(m.layout.transcriptWidth) {
				for _, run := range row.runs {
					if _, hint := chipHint(run.Act); hint != "" {
						m.hover = hoverKey{area: hitTranscript, act: run.Act}
					}
				}
			}
		} else {
			m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModAlt}))
			for i, a := range m.messageActions() {
				if strings.HasPrefix(a.id, "show:") {
					m.actionIndex = i
				}
			}
			m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
		}
		for _, r := range "typed-draft" {
			m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
		}
		view := sgrCodes.ReplaceAllString(m.View().Content, "")
		if !strings.Contains(view, "typed-draft") {
			t.Fatalf("hover %v: the draft is covered: %q", hover, view)
		}
	}
}

// A hovered chip stays visible and clickable under its own hint, at a size
// where the hint would otherwise cover it.
func TestChatHoveredChipStaysClickable(t *testing.T) {
	m, _, opened := commandChatModel(t)
	m.Update(tea.WindowSizeMsg{Width: 20, Height: 12})
	m.View()
	x, y := -1, -1
	for i, row := range m.lastTranscript {
		cx := m.layout.transcriptX
		for _, r := range row.runs {
			if _, hint := chipHint(r.Act); hint != "" && x < 0 {
				x, y = cx, m.layout.bodyTop+i-m.scroll
				m.hover = hoverKey{area: hitTranscript, act: r.Act}
			}
			cx += m.widthMethod.StringWidth(r.Text)
		}
	}
	if y < m.layout.bodyTop || y >= m.layout.bodyTop+m.layout.bodyHeight {
		t.Skipf("the chip is not on screen at 20x12 (row %d)", y)
	}
	m.Update(tea.MouseMotionMsg(tea.Mouse{X: x, Y: y})) // the hover as the pointer makes it
	m.View()
	m.Update(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
	_, cmd := m.Update(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
	drain(m, cmd)
	if len(*opened) != 1 {
		t.Fatalf("a click on the hovered chip opened %d", len(*opened))
	}
}

// An attachment before the fence leaves the card on its own fence.
func TestChatAttachmentBeforeAFenceKeepsTheCard(t *testing.T) {
	m, _, _ := commandChatModel(t)
	msg := attachmentMessage("c", "see [Image #1] then\n\n```yoloctl\nfollow -- /p/notes.md\n```\n", "dog.png")
	m.Update(IncomingMsg{Message: msg})
	for i := range m.messages {
		if m.messages[i].ID != "c" {
			continue
		}
		for _, dl := range m.body(&m.messages[i], 60).lines {
			if dl.Fence == markdownview.FenceOpen && dl.Text == markdownview.CommandInfo {
				if dl.Block != "follow --space trial -- /p/notes.md" {
					t.Fatalf("the card's Copy text: %q", dl.Block)
				}
				return
			}
		}
	}
	t.Fatal("no command fence")
}

// A reserved image character inside a fence keeps it code (chat turns it
// into a space only for display); one in the prose before a fence does not
// move that fence's card.
func TestChatImageCharactersAndCards(t *testing.T) {
	m, _, _ := commandChatModel(t)
	p := string(chatimage.Placeholder)
	m.Update(IncomingMsg{Message: Message{ID: "d", Text: "```yoloctl\nfollow" + p + "-- /p/notes.md\n```\n"}})
	m.Update(IncomingMsg{Message: Message{ID: "e", Text: "an " + p + p + " image\n\n```yoloctl\nfollow -- /p/notes.md\n```\n"}})
	for i := range m.messages {
		id := m.messages[i].ID
		if id != "d" && id != "e" {
			continue
		}
		for _, dl := range m.body(&m.messages[i], 60).lines {
			if dl.Fence != markdownview.FenceOpen || dl.Text != markdownview.CommandInfo {
				continue
			}
			pinned := dl.Block == "follow --space trial -- /p/notes.md"
			if id == "d" && pinned || id == "e" && !pinned {
				t.Fatalf("message %s: Copy text %q", id, dl.Block)
			}
		}
	}
}

// A screenshot in a table, in prose or after the fence: Copy code returns the
// whole pinned command (the table's re-parse widens the attachment token, and
// the fence's place moves with it).
func TestChatScreenshotsKeepTheCommandCard(t *testing.T) {
	const fence = "```yoloctl\nfollow -- /p/notes.md\n```"
	const table = "| Step | Screenshot |\n| --- | --- |\n| 1 | [Image #1] |"
	for _, text := range []string{"[Image #1]\n\n" + fence, fence + "\n\n" + table, table + "\n\n" + fence} {
		m, _, _ := commandChatModel(t)
		msg := attachmentMessage("steps", text, "expected.png")
		var copied string
		m.opts.Copy = func(s string) tea.Cmd { copied = s; return nil }
		m.Update(IncomingMsg{Message: msg})
		m.View()
		m.pick(messageKey(msg))
		m.runAction("code")
		if copied != "follow --space trial -- /p/notes.md" {
			t.Fatalf("%q: Copy code returned %q", text, copied)
		}
	}
}

// archyAstra2's fixture: a table with a screenshot, then a refused fence and
// a valid one, with and without diagrams. The refused fence stays code and
// the valid one keeps its pinned line, also where the chips' literal
// re-parse falls back to the attachment text.
func TestChatTableScreenshotThenFences(t *testing.T) {
	const good = "follow -- /p/notes.md"
	const pinned = "follow --space trial -- /p/notes.md"
	const bad = "follow" + string(chatimage.Placeholder) + "-- /p/notes.md"
	const table = "| Evidence | Result |\n|---|---|\n| [Image #1] | passed |"
	for _, diagram := range []bool{false, true} {
		m, _, _ := commandChatModel(t)
		intro := ""
		if diagram {
			m.opts.Mermaid = &fakeDiagrams{rows: 2}
			intro = chatFence(1) + "\n\n"
		}
		fence := func(s string) string { return "```yoloctl\n" + s + "\n```" }
		msg := attachmentMessage("combined", intro+table+"\n\n"+fence(bad)+"\n\n"+fence(good), "résultat.png")
		_, cmd := m.Update(IncomingMsg{Message: msg})
		if diagram {
			settle(t, m, cmd)
		}
		m.View()
		m.pick(messageKey(msg))
		var blocks []string
		for _, line := range m.body(m.selectedMessage(), 44).lines {
			if line.Fence == markdownview.FenceOpen && line.Text == markdownview.CommandInfo {
				blocks = append(blocks, line.Block)
			}
		}
		if len(blocks) != 2 || strings.TrimSpace(blocks[0]) == pinned || blocks[1] != pinned {
			t.Fatalf("diagrams %v: %q", diagram, blocks)
		}
	}
}

// archyAstra2's fallback case: an attachment inside an HTML comment, one in
// visible text, then a fence. The chips' literal re-parse finds the hidden
// token zero times and falls back to the attachment text; the visible file
// shows and Copy keeps the pinned line.
func TestCommentedAttachmentKeepsTheVisibleFileAndPinnedCopy(t *testing.T) {
	m, _, _ := commandChatModel(t)
	msg := twoImages()
	msg.Text = "<!-- [Image #1] -->\n\nResult: [Image #2]\n\n```yoloctl\nfollow -- /p/notes.md\n```"
	for i := range msg.Attachments {
		msg.Attachments[i].At = strings.Index(msg.Text, imageLabel(i+1))
	}
	var copied string
	m.opts.Copy = func(v string) tea.Cmd { copied = v; return nil }
	m.Update(IncomingMsg{Message: msg})
	m.View()
	m.pick(messageKey(msg))
	var visible strings.Builder
	for _, line := range m.body(m.selectedMessage(), 60).lines {
		if !line.Hidden {
			visible.WriteString(line.Text)
			visible.WriteByte('\n')
		}
	}
	if strings.Contains(visible.String(), "one.png") || !strings.Contains(visible.String(), "two.png") {
		t.Errorf("visible file label: got %q", visible.String())
	}
	m.runAction("code")
	if want := "follow --space trial -- /p/notes.md"; copied != want {
		t.Errorf("Copy code returned %q; want %q", copied, want)
	}
}
