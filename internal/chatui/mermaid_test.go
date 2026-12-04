package chatui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/mermaid"
)

// fakeDiagrams caches what it renders like the client; rows sets the
// drawing height and busy makes renders transient.
type fakeDiagrams struct {
	mu         sync.Mutex
	cache      map[diagramKey]mermaid.Result
	renders    []diagramKey
	ctxs       []context.Context
	rows       int
	busy       bool
	busySource string
	fitBelow   int
}

func (f *fakeDiagrams) Render(ctx context.Context, source string, width int, _ ansi.Method) mermaid.Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := diagramKey{source, width}
	f.renders = append(f.renders, k)
	f.ctxs = append(f.ctxs, ctx)
	if f.busy || f.busySource != "" && strings.Contains(source, f.busySource) {
		return mermaid.Result{Status: mermaid.Busy}
	}
	lines := []string{"drawn " + strings.Fields(source)[2]}
	for range f.rows - 1 {
		lines = append(lines, "│")
	}
	r := mermaid.Result{Status: mermaid.OK, Lines: lines, FittedTopDown: width < f.fitBelow}
	if f.cache == nil {
		f.cache = map[diagramKey]mermaid.Result{}
	}
	f.cache[k] = r
	return r
}

func (f *fakeDiagrams) Lookup(source string, width int, _ ansi.Method) (mermaid.Result, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.cache[diagramKey{source, width}]
	return r, ok
}

func (f *fakeDiagrams) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.renders) }

type resizeDiagrams struct {
	fakeDiagrams
	natural mermaid.Result
}

func (f *resizeDiagrams) Render(ctx context.Context, source string, width int, method ansi.Method) mermaid.Result {
	result := f.fakeDiagrams.Render(ctx, source, width, method)
	if width == 50 {
		result = mermaid.Result{Status: mermaid.TooWide, NeedCols: 200}
		f.cache[diagramKey{source, width}] = result
	}
	return result
}

func (f *resizeDiagrams) RenderNatural(context.Context, string, ansi.Method) mermaid.Result {
	f.natural = mermaid.Result{Status: mermaid.OK, Columns: 200, Lines: []string{strings.Repeat("x", 200)}}
	return f.natural
}

func (f *resizeDiagrams) LookupNatural(string, ansi.Method) (mermaid.Result, bool) {
	return f.natural, f.natural.Status == mermaid.OK
}

func TestChatRefitsRetainedNaturalDiagramAfterResize(t *testing.T) {
	f := &resizeDiagrams{}
	m := diagramChat(t, &f.fakeDiagrams, 80, 24)
	m.opts.Mermaid = f
	arriveText(m, "a", chatFence(1))
	settle(t, m, nil)
	if body := m.bodyCache["server:a"]; !body.outcomes[0].Clipped || body.pending[0] {
		t.Fatal("expected a settled crop at the first width")
	}

	_, cmd := m.Update(tea.WindowSizeMsg{Width: 140, Height: 24})
	m.View()
	preview := m.bodyCache["server:a"]
	if !preview.pending[0] || !preview.outcomes[0].Clipped || len(preview.outcomes[0].Lines[0]) != 104 {
		t.Fatalf("expected the resized crop during fitting: %+v", preview.outcomes[0])
	}
	settle(t, m, cmd)
	body := m.bodyCache["server:a"]
	if len(f.renders) != 2 || f.renders[1].width != 104 || body.pending[0] ||
		body.outcomes[0].Clipped || !slices.Equal(body.outcomes[0].Lines, []string{"drawn n1"}) {
		t.Fatalf("fit attempts %v, resized drawing %+v", f.renders, body.outcomes[0])
	}
}

func chatFence(n int) string { return fmt.Sprintf("```mermaid\nflowchart LR\n n%d --> x\n```", n) }

func diagramChat(t *testing.T, f *fakeDiagrams, width, height int) *Model {
	t.Helper()
	m := New(Options{Space: "trial", Nick: "human", Mermaid: f, Send: func(Outgoing) tea.Cmd { return nil }})
	m.Update(ConnectionMsg{Connected: true})
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

// settle runs the diagram commands the way the program would, painting
// between updates, until nothing is left.
func settle(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	m.View()
	if cmd == nil {
		_, cmd = m.Update(diagramSettleMsg{})
	}
	queue := []tea.Cmd{cmd}
	for n := 0; len(queue) > 0; n++ {
		if n > 2000 {
			t.Fatal("diagram updates never settle")
		}
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case diagramResultMsg, diagramSettleMsg:
			_, next := m.Update(msg)
			m.View()
			queue = append(queue, next)
		}
	}
}

func arriveText(m *Model, id, text string) {
	m.Update(IncomingMsg{Message: Message{ID: id, Nick: "x", Text: text}})
}

// shownDiagrams counts the drawings and notes the visible rows show.
func shownDiagrams(m *Model) (drawings, notes []string) {
	rows := m.built.rows[min(m.scroll, len(m.built.rows)):min(m.scroll+m.lastBodyHeight, len(m.built.rows))]
	for _, row := range rows {
		body := m.bodyCache[row.key]
		if row.line < 0 || row.line >= len(body.lines) || row.offset != 0 {
			continue
		}
		dl := body.lines[row.line]
		switch {
		case dl.Diagram > 0 && strings.HasPrefix(dl.Text, "drawn"):
			drawings = append(drawings, dl.Text)
		case dl.Decor && (strings.HasPrefix(dl.Text, "mermaid:") || dl.Text == "drawn top-down to fit"):
			notes = append(notes, dl.Text)
		}
	}
	return drawings, notes
}

func TestChatDrawsAVisibleFenceAndQuotesItsSource(t *testing.T) {
	f := &fakeDiagrams{}
	m := diagramChat(t, f, 80, 24)
	text := "look:\n" + chatFence(1) + "\nok"
	arriveText(m, "a", text)
	settle(t, m, nil)
	drawings, notes := shownDiagrams(m)
	if len(drawings) != 1 || len(notes) != 0 || f.count() != 1 {
		t.Fatalf("drawings %q notes %q renders %d", drawings, notes, f.count())
	}
	if f.renders[0].width != markdownview.DiagramWidth(m.lastTextWidth) {
		t.Fatalf("rendered at %d, the card's inner width is %d", f.renders[0].width, markdownview.DiagramWidth(m.lastTextWidth))
	}
	// The whole drawing quotes the exact fence source.
	i := m.indexOf("server:a")
	body := m.body(&m.messages[i], m.lastTextWidth)
	first, last := -1, -1
	for n, dl := range body.lines {
		if dl.Diagram > 0 {
			if first < 0 {
				first = n
			}
			last = n
		}
	}
	highlight(m, "a", first, 0, last, len(body.lines[last].Text))
	got, _, why := m.quoteSource(i)
	if why != "" || len(got) == 0 || joinQuote(got) != chatFence(1) {
		t.Fatalf("quote %q (%s)", joinQuote(got), why)
	}
}

// A render runs under the view's context, so closing the view stops a render
// that waits for the worker and starts none.
func TestChatRendersUnderTheViewContext(t *testing.T) {
	f := &fakeDiagrams{}
	m := diagramChat(t, f, 80, 24)
	arriveText(m, "a", chatFence(1))
	settle(t, m, nil)
	if len(f.ctxs) != 1 || f.ctxs[0].Err() == nil {
		t.Fatalf("completed render did not release its context: %v", f.ctxs)
	}
	arriveText(m, "b", chatFence(2))
	m.View()
	_, pending := m.Update(diagramSettleMsg{})
	m.CloseLinks()
	settle(t, m, pending)
	if f.count() != 1 {
		t.Fatal("queued render started after close")
	}
}

// Twenty fence occurrences on a screen draw, repeated sources included and
// rendered once; the visible ones past them show source with a note.
func TestChatScreenDrawsTwentyOccurrences(t *testing.T) {
	f := &fakeDiagrams{}
	m := diagramChat(t, f, 100, 200)
	arriveText(m, "a", strings.Repeat(chatFence(1)+"\n", 22))
	settle(t, m, nil)
	drawings, notes := shownDiagrams(m)
	if len(drawings) != maxScreenDiagrams || len(notes) != 2 || notes[0] != diagramTooMany || f.count() != 1 {
		t.Fatalf("drawings %d notes %q renders %d", len(drawings), notes, f.count())
	}
}

// Scrolling is a new screen: its fences are counted again, so a fence past
// the twentieth draws once an earlier one leaves the screen.
func TestChatScrollingRecountsTheScreen(t *testing.T) {
	f := &fakeDiagrams{}
	m := diagramChat(t, f, 100, 160)
	for n := range 30 {
		arriveText(m, fmt.Sprintf("m%02d", n), chatFence(n))
	}
	key := func(k rune, mod tea.KeyMod) {
		_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: k, Mod: mod}))
		settle(t, m, cmd)
	}
	settle(t, m, nil)
	for m.scroll > 0 {
		key(tea.KeyPgUp, 0)
	}
	drawings, notes := shownDiagrams(m)
	if len(drawings) != maxScreenDiagrams || len(notes) == 0 || drawings[0] != "drawn n0" || drawings[19] != "drawn n19" {
		t.Fatalf("top screen: drawings %q notes %q", drawings, notes)
	}
	if _, ok := f.Lookup("flowchart LR\n n20 --> x", markdownview.DiagramWidth(m.lastTextWidth), m.widthMethod); ok {
		t.Fatal("the 21st fence on the screen was rendered")
	}
	// One message further down: n0 leaves, n20 is now within the twenty.
	top := m.built.rows[m.scroll].key
	for m.built.rows[m.scroll].key == top {
		key(tea.KeyDown, tea.ModCtrl)
	}
	drawings, _ = shownDiagrams(m)
	if len(drawings) > maxScreenDiagrams || drawings[0] != "drawn n1" || !slices.Contains(drawings, "drawn n20") {
		t.Fatalf("scrolled screen: drawings %q", drawings)
	}
	if len(m.diagrams.eligible) > maxScreenDiagrams {
		t.Fatalf("%d eligible", len(m.diagrams.eligible))
	}
}

// A fence cut by the bottom of the screen counts: its first rows are on it.
func TestChatPartlyVisibleFenceCounts(t *testing.T) {
	f := &fakeDiagrams{rows: 30}
	m := diagramChat(t, f, 100, 24)
	arriveText(m, "a", chatFence(1))
	settle(t, m, nil)
	// A tall drawing at the bottom: the view follows; the fence is drawn.
	drawings, _ := shownDiagrams(m)
	body := m.bodyCache["server:a"]
	if got := body.outcomes[0]; !got.Clipped || len(got.Lines) != max(1, m.lastBodyHeight/2) || !strings.Contains(got.Controls.Range, "/30") {
		t.Fatalf("outcome %+v, drawings %q", body.outcomes[0], drawings)
	}
	// Scrolled to show only its first rows, it stays drawn.
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
	settle(t, m, cmd)
	if body := m.bodyCache["server:a"]; body.outcomes[0].Lines == nil {
		t.Fatal("a partly visible fence fell back")
	}
}

func TestChatDiagramPansLocallyAndRestoresTextAfterSource(t *testing.T) {
	f := &fakeDiagrams{rows: 30}
	m := diagramChat(t, f, 100, 24)
	arriveText(m, "a", chatFence(1))
	settle(t, m, nil)
	ref := fenceRef{"server:a", 0}
	press := func(key tea.KeyPressMsg) {
		_, cmd := m.Update(key)
		settle(t, m, cmd)
	}
	press(tea.KeyPressMsg{Code: 'd', Mod: tea.ModAlt})
	if m.diagrams.pan.ID != m.diagrams.cards[ref].id || m.diagrams.pan.ID == "" {
		t.Fatal("Alt+D did not focus the displayed canvas")
	}
	// Lose the renderer cache while the card is open. Focused arrows affect
	// only this occurrence and do not request work or move the transcript.
	clear(f.cache)
	start := m.scroll
	press(tea.KeyPressMsg{Code: tea.KeyDown})
	if got := m.diagrams.cards[ref]; got.position.Row != 1 || m.scroll != start || f.count() != 1 {
		t.Fatalf("unexpected pan: row %d, transcript %d → %d, renders %d", got.position.Row, start, m.scroll, f.count())
	}
	press(tea.KeyPressMsg{Code: 's', Text: "s"})
	if got := m.bodyCache[ref.key].outcomes[0]; !got.Controls.Source || got.Lines != nil {
		t.Fatalf("source mode: %+v", got)
	}
	press(tea.KeyPressMsg{Code: 's', Text: "s"})
	if got := m.bodyCache[ref.key].outcomes[0]; got.Controls.Source || !strings.HasPrefix(got.Controls.Range, "Rows 2–") {
		t.Fatalf("text did not restore its position: %+v", got)
	}
	press(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.diagrams.pan.ID != "" || f.count() != 1 {
		t.Fatalf("Esc left pan active or redrew the source: %q, %d renders", m.diagrams.pan.ID, f.count())
	}
}

// Drawings taller than the code they replace move rows; the counts settle
// instead of switching fences back and forth.
func TestChatTallDrawingsSettle(t *testing.T) {
	f := &fakeDiagrams{rows: 12}
	m := diagramChat(t, f, 100, 30)
	for n := range 8 {
		arriveText(m, fmt.Sprintf("m%d", n), chatFence(n))
	}
	settle(t, m, nil) // fails if it never settles
	drawings, notes := shownDiagrams(m)
	if len(drawings) == 0 || len(notes) != 0 {
		t.Fatalf("drawings %q notes %q", drawings, notes)
	}
	renders := f.count()
	settle(t, m, nil)
	if f.count() != renders {
		t.Fatal("a settled screen rendered again")
	}
}

// A result for a width the view no longer uses is not shown: the body
// asks again at its current width.
func TestChatResizeRequestsTheNewWidth(t *testing.T) {
	f := &fakeDiagrams{}
	m := diagramChat(t, f, 80, 24)
	arriveText(m, "a", chatFence(1))
	m.View()
	m.Update(diagramSettleMsg{}) // makes it eligible
	m.View()
	_, request := m.Update(diagramSettleMsg{})
	if request == nil || m.diagramActive == nil {
		t.Fatal("no request")
	}
	_, resized := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24}) // while it renders
	settle(t, m, tea.Batch(request, resized))
	if f.count() != 1 || f.renders[0].width != markdownview.DiagramWidth(m.lastTextWidth) {
		t.Fatalf("renders %+v", f.renders)
	}
	if drawings, _ := shownDiagrams(m); len(drawings) != 1 {
		t.Fatalf("drawings %q", drawings)
	}
}

func TestChatMermaidFitFollowsParticipantsWidth(t *testing.T) {
	f := &fakeDiagrams{fitBelow: 100}
	m := diagramChat(t, f, 80, 24)
	text := "```mermaid\ngraph LR\nA[Review the report] -->|accept| B[Prepare the candidate] --> C[Review the candidate] --> D[Run the check] --> E[Post the result]\n```"
	arriveText(m, "a", text)
	check := func(width int, fitted bool, cmd tea.Cmd) {
		t.Helper()
		settle(t, m, cmd)
		drawings, notes := shownDiagrams(m)
		if len(drawings) != 1 || fitted && !slices.Equal(notes, []string{"drawn top-down to fit"}) || !fitted && len(notes) != 0 {
			t.Fatalf("width %d: drawings %q, notes %q", width, drawings, notes)
		}
		if _, ok := f.cache[diagramKey{m.bodyCache["server:a"].fences[0], width}]; !ok {
			t.Fatalf("no cached diagram for width %d; renders %+v", width, f.renders)
		}
	}
	check(50, true, nil)
	i := m.indexOf("server:a")
	for n, line := range m.body(&m.messages[i], m.lastTextWidth).lines {
		if line.Diagram > 0 {
			highlight(m, "a", n, 0, n, len(line.Text))
			got, _, why := m.quoteSource(i)
			if why != "" || joinQuote(got) != text {
				t.Fatalf("fitted diagram quoted as %q (%s)", joinQuote(got), why)
			}
			break
		}
	}
	_, resized := m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	check(84, true, resized)
	participants := tea.KeyPressMsg(tea.Key{Code: 'p', Mod: tea.ModCtrl})
	_, toggled := m.Update(participants)
	check(113, false, toggled)
	_, toggled = m.Update(participants)
	check(84, true, toggled)
	if f.count() != 3 {
		t.Fatalf("expected one render per width, got %+v", f.renders)
	}
}

func TestChatSmallestBusyAdvancesQueue(t *testing.T) {
	f := &fakeDiagrams{busySource: "n1 -->"}
	m := diagramChat(t, f, 100, 40)
	arriveText(m, "a", chatFence(22)+"\n"+chatFence(1))
	settle(t, m, nil)
	drawn, notes := shownDiagrams(m)
	if f.count() != 2 || !strings.Contains(f.renders[0].source, "n1 -->") ||
		len(drawn) != 1 || drawn[0] != "drawn n22" || strings.Join(notes, "") != "mermaid: not drawn (renderer busy)" {
		t.Fatalf("requests=%+v drawn=%q notes=%q", f.renders, drawn, notes)
	}
	settle(t, m, nil)
	if f.count() != 2 {
		t.Fatal("settling retried a busy fence")
	}
	f.busySource = ""
	_, resized := m.Update(tea.WindowSizeMsg{Width: 100, Height: 41})
	settle(t, m, resized)
	if f.count() != 3 {
		t.Fatalf("new screen did not retry once: %+v", f.renders)
	}
}

// A transient answer shows its reason and is not asked again on the same
// screen; a new screen asks again.
func TestChatTransientAnswerWaitsForANewScreen(t *testing.T) {
	f := &fakeDiagrams{busy: true}
	m := diagramChat(t, f, 80, 24)
	arriveText(m, "a", chatFence(1))
	settle(t, m, nil)
	if _, notes := shownDiagrams(m); len(notes) != 1 || notes[0] != "mermaid: not drawn (renderer busy)" || f.count() != 1 {
		t.Fatalf("notes %q renders %d", notes, f.count())
	}
	settle(t, m, nil)
	if f.count() != 1 {
		t.Fatal("asked again on the same screen")
	}
	f.busy = false
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 90, Height: 24})
	settle(t, m, cmd)
	if drawings, _ := shownDiagrams(m); len(drawings) != 1 {
		t.Fatalf("drawings %q after a new screen", drawings)
	}
}

func TestChatWithoutRendererKeepsCodeCards(t *testing.T) {
	m, _ := readyModel()
	arriveText(m, "a", chatFence(1))
	m.View()
	if drawings, notes := shownDiagrams(m); len(drawings) != 0 || len(notes) != 0 {
		t.Fatalf("drawings %q notes %q", drawings, notes)
	}
}

// contentVisible are the fences whose code or drawing rows are on screen.
func contentVisible(m *Model) map[fenceRef]bool {
	out := map[fenceRef]bool{}
	for _, r := range m.built.rows[min(m.scroll, len(m.built.rows)):min(m.scroll+m.lastBodyHeight, len(m.built.rows))] {
		if ref, ok := m.fenceOf(r); ok && r.kind == rowBody {
			out[ref] = true
		}
	}
	return out
}

// Scrolling inside one long message is a new screen too: a fence that left
// it gives its place to the next, in both directions.
func TestChatScrollingInsideAMessageRecounts(t *testing.T) {
	f := &fakeDiagrams{}
	m := diagramChat(t, f, 100, 160)
	var text strings.Builder
	for n := range 40 {
		fmt.Fprintln(&text, chatFence(n))
	}
	arriveText(m, "a", text.String())
	key := func(k rune, mod tea.KeyMod) {
		_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: k, Mod: mod}))
		settle(t, m, cmd)
	}
	settle(t, m, nil)
	for m.scroll > 0 {
		key(tea.KeyPgUp, 0)
	}
	check := func(step string) {
		t.Helper()
		visible := contentVisible(m)
		for ref := range m.diagrams.eligible {
			if !visible[ref] {
				t.Fatalf("%s: fence %d holds a place off the screen", step, ref.occ)
			}
		}
		if drawings, notes := shownDiagrams(m); len(notes) > 0 && len(m.diagrams.eligible) != maxScreenDiagrams {
			t.Fatalf("%s: %d drawings with too-many notes", step, len(drawings))
		}
	}
	for n := range 30 {
		key(tea.KeyDown, tea.ModCtrl)
		check(fmt.Sprintf("down %d", n))
	}
	for n := range 30 {
		key(tea.KeyUp, tea.ModCtrl)
		check(fmt.Sprintf("up %d", n))
	}
}

// Only the height changes: still a new screen, so a busy answer is asked
// again; on the same screen it is not.
func TestChatNewHeightRetriesABusyAnswer(t *testing.T) {
	f := &fakeDiagrams{busy: true}
	m := diagramChat(t, f, 80, 24)
	arriveText(m, "a", chatFence(1))
	settle(t, m, nil)
	f.busy = false
	settle(t, m, nil)
	if f.count() != 1 {
		t.Fatal("asked again on the same screen")
	}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 25})
	settle(t, m, cmd)
	if drawings, notes := shownDiagrams(m); len(drawings) != 1 || len(notes) != 0 || f.count() != 2 {
		t.Fatalf("drawings %q notes %q renders %d", drawings, notes, f.count())
	}
}

// A paused reading position stays on its line when a drawing arrives above
// it, taller or shorter than the code, and inside the fence on its row.
func TestChatReadingPositionSurvivesDrawings(t *testing.T) {
	for _, c := range []struct {
		rows   int
		target string
	}{{12, "TARGET"}, {1, "TARGET"}, {12, "intro"}, {3, "flowchart LR"}} {
		f := &fakeDiagrams{rows: c.rows}
		m := diagramChat(t, f, 80, 24)
		arriveText(m, "a", "intro\n"+chatFence(1)+"\nTARGET\n"+strings.Repeat("tail\n", 60))
		m.follow, m.scroll, m.anchor = false, 0, nil
		m.View()
		m.Update(diagramSettleMsg{})
		m.View()
		_, request := m.Update(diagramSettleMsg{})
		if request == nil {
			t.Fatal("no request")
		}
		body := m.bodyCache["server:a"]
		at := -1
		for i, l := range body.lines {
			if l.Text == c.target {
				at = i
			}
		}
		m.anchor = &viewAnchor{key: "server:a", line: at}
		m.View()
		settle(t, m, request)
		row := m.built.rows[m.scroll]
		got := m.bodyCache[row.key].lines[row.line].Text
		want := c.target
		if c.target == "flowchart LR" {
			want = "drawn n1" // the fence's first content row
		}
		if got != want {
			t.Fatalf("%d-row drawing: position on %q moved to %q", c.rows, c.target, got)
		}
	}
}

// A fence's note row belongs to it: a busy note that goes away on a new
// screen (replaced by the drawing) keeps a paused position after the fence.
func TestChatReadingPositionSurvivesANoteGoingAway(t *testing.T) {
	f := &fakeDiagrams{busy: true}
	m := diagramChat(t, f, 80, 24)
	arriveText(m, "a", "intro\n"+chatFence(1)+"\nTARGET\n"+strings.Repeat("tail\n", 60))
	m.follow, m.scroll, m.anchor = false, 0, nil
	settle(t, m, nil)
	body := m.bodyCache["server:a"]
	at := -1
	for i, l := range body.lines {
		if l.Text == "TARGET" {
			at = i
		}
	}
	if note := body.lines[at-1]; !strings.HasPrefix(note.Text, "mermaid: not drawn") || body.fenceAt[at-1] != 0 {
		t.Fatalf("line before TARGET %q, fence %d", note.Text, body.fenceAt[at-1])
	}
	m.anchor = &viewAnchor{key: "server:a", line: at}
	f.busy = false
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 25})
	settle(t, m, cmd)
	row := m.built.rows[m.scroll]
	if got := m.bodyCache[row.key].lines[row.line].Text; got != "TARGET" {
		t.Fatalf("position moved to %q", got)
	}
	if drawings, notes := shownDiagrams(m); len(drawings) != 0 && len(notes) != 0 {
		t.Fatalf("drawings %q notes %q", drawings, notes)
	}
}

// carryLine maps every display line to a line of the rebuilt body; a line
// outside the fences to the same text, whatever the fences show before and
// after.
func FuzzCarryLine(f *testing.F) {
	f.Add("intro\n```mermaid\nflowchart LR\n A --> B\n```\nafter\n```mermaid\nx\n```\nend", uint8(1), uint8(9))
	f.Add("```mermaid\n```", uint8(0), uint8(3))
	f.Fuzz(func(t *testing.T, text string, before, after uint8) {
		if len(text) > 2048 {
			return
		}
		parse := func(seed uint8) cachedBody {
			n := 0
			var body cachedBody
			lookup := func(string) (markdownview.Diagram, bool) {
				n++
				switch (int(seed) + n) % 3 {
				case 0:
					return markdownview.Diagram{Note: "mermaid: not drawn (x)"}, true
				case 1:
					return markdownview.Diagram{Lines: make([]string, 1+(int(seed)+n)%5)}, true
				}
				return markdownview.Diagram{}, false
			}
			body.lines = markdownview.Parse(text, markdownview.ParseOptions{Method: ansi.WcWidth, Diagrams: lookup}).Lines
			body.fenceAt = fenceLines(body.lines, n)
			return body
		}
		old, next := parse(before), parse(after)
		for line := range old.lines {
			got, _ := carryLine(old, next, line, 0)
			if got < 0 || got >= len(next.lines) {
				t.Fatalf("line %d carried to %d of %d", line, got, len(next.lines))
			}
			if old.fenceAt[line] < 0 && next.lines[got].Text != old.lines[line].Text {
				t.Fatalf("line %d %q carried to %d %q", line, old.lines[line].Text, got, next.lines[got].Text)
			}
		}
	})
}

// An image chip in the same message, in a paragraph or in a table (whose
// chips fall back to a literal re-parse), never stops its mermaid fence from
// drawing; the fence map follows the final lines through resize and source
// toggles. (After astra-architect2's composition probe.)
func TestChatDiagramBesideAnImageChip(t *testing.T) {
	for name, prefix := range map[string]string{
		"paragraph": "[Image #1]\n\n",
		"table":     "| image |\n| --- |\n| [Image #1] |\n\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeDiagrams{}
			m := diagramChat(t, f, 100, 40)
			msg := attachmentMessage("88eb4b77-cfbd-4b90-aec6-538014c4108d", prefix+chatFence(1), "a`b`*c*|d.png")
			m.Update(IncomingMsg{Message: msg})
			settle(t, m, nil)
			if drawings, notes := shownDiagrams(m); len(drawings) != 1 || len(notes) != 0 || f.count() != 1 {
				t.Fatalf("drawings %q notes %q renders %d", drawings, notes, f.count())
			}
			key := messageKey(m.messages[len(m.messages)-1])
			body := m.bodyCache[key]
			if len(body.fenceAt) != len(body.lines) {
				t.Fatalf("fence map has %d entries for %d lines", len(body.fenceAt), len(body.lines))
			}
			_, cmd := m.Update(tea.WindowSizeMsg{Width: 90, Height: 40})
			settle(t, m, cmd)
			if drawings, _ := shownDiagrams(m); len(drawings) != 1 {
				t.Fatalf("after resize: drawings %q", drawings)
			}
			for range 2 { // source view and back
				_, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: 's', Mod: tea.ModCtrl}))
				settle(t, m, cmd)
			}
			if drawings, _ := shownDiagrams(m); len(drawings) != 1 {
				t.Fatalf("after the source toggle: drawings %q", drawings)
			}
		})
	}
}

// The keys a reader uses on a drawing: Alt+Q over the whole drawing puts its
// fence source in the draft, and Ctrl+S shows the fence source in place of
// the drawing and back, redrawing from the cache.
func TestChatKeysQuoteADrawingAndToggleItsSource(t *testing.T) {
	f := &fakeDiagrams{}
	m := diagramChat(t, f, 80, 24)
	m.opts.Clipboard, m.copyOnSelect = "off", false
	arriveText(m, "a", "look:\n"+chatFence(1)+"\nok")
	settle(t, m, nil)
	body := m.bodyCache["server:a"]
	first, last := -1, -1
	for n, dl := range body.lines {
		if dl.Diagram > 0 {
			if first < 0 {
				first = n
			}
			last = n
		}
	}
	if first < 0 {
		t.Fatal("no drawing")
	}
	highlight(m, "a", first, 0, last, len(body.lines[last].Text))
	m.focus = focusMessages
	press(m, 'q', tea.ModAlt)
	want := "> " + strings.ReplaceAll(chatFence(1), "\n", "\n> ") + "\n\n"
	if m.Draft() != want || m.replyTo != "a" || m.focus != focusComposer {
		t.Fatalf("draft %q (want %q) reply %q focus %v", m.Draft(), want, m.replyTo, m.focus)
	}

	shownText := func() string {
		var b strings.Builder
		for _, row := range m.built.rows[min(m.scroll, len(m.built.rows)):min(m.scroll+m.lastBodyHeight, len(m.built.rows))] {
			if lines := m.bodyCache[row.key].lines; row.line >= 0 && row.line < len(lines) && row.offset == 0 {
				b.WriteString(lines[row.line].Text + "\n")
			}
		}
		return b.String()
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 's', Mod: tea.ModCtrl}))
	settle(t, m, cmd)
	if drawings, _ := shownDiagrams(m); len(drawings) != 0 || !strings.Contains(shownText(), "```mermaid") || !strings.Contains(shownText(), "n1 --> x") {
		t.Fatalf("source view shows drawings %q and\n%s", drawings, shownText())
	}
	_, cmd = m.Update(tea.KeyPressMsg(tea.Key{Code: 's', Mod: tea.ModCtrl}))
	settle(t, m, cmd)
	if drawings, _ := shownDiagrams(m); len(drawings) != 1 || strings.Contains(shownText(), "```mermaid") || f.count() != 1 {
		t.Fatalf("back from source: drawings %q renders %d\n%s", drawings, f.count(), shownText())
	}
}
