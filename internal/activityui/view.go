// Package activityui is the read-only live view of a space's operations:
// what the controller recorded about who ran what, on what, and how it
// ended. It shows the controller's records as they are and never runs,
// repeats or approves anything. Its rows say no more than a record proves.
package activityui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/controller"
)

// Operation is one record of the controller's watch frame.
type Operation = controller.WatchedOperation

// FrameMsg delivers the controller's current list.
type FrameMsg struct{ Frame controller.ReceiptWatchFrame }

// LostMsg says the list stream ended; the command opens it again.
type LostMsg struct{ Err error }

// Options configure a view.
type Options struct {
	Space string
	// Operation selects that record and opens its steps (--operation).
	Operation string
	// Host enables the hint naming the host's own record command.
	Host  bool
	Color bool
	// Now replaces the wall clock (tests).
	Now func() time.Time
}

type tick struct{}

// Model is the bubbletea model of the view.
type Model struct {
	opt           Options
	width, height int
	frame         controller.ReceiptWatchFrame
	ops           []Operation
	loaded        bool
	lost          string
	// selectedID is the record the person chose (or --operation named).
	// A new frame never changes it; only a key does. selected is its last
	// row, where a key continues when the record is gone.
	selectedID string
	selected   int
	details    bool
	filtering  bool
	filter     string
	spin       int
}

// New returns a view waiting for its first frame.
func New(o Options) Model {
	if o.Now == nil {
		o.Now = time.Now
	}
	return Model{opt: o, width: 100, height: 30, selectedID: o.Operation, details: o.Operation != ""}
}

func (m Model) Init() tea.Cmd { return next() }

// next ticks the running durations and the spinner; it fetches nothing.
func next() tea.Cmd { return tea.Tick(time.Second, func(time.Time) tea.Msg { return tick{} }) }

func running(o Operation) bool { return o.State == "pending" }

func endTime(o Operation) time.Time {
	switch {
	case !o.Finished.IsZero():
		return o.Finished
	case o.Completion != nil && !o.Completion.At.IsZero():
		return o.Completion.At
	case o.Recovery != nil && !o.Recovery.At.IsZero():
		return o.Recovery.At
	}
	return o.Started
}

// sortOps puts running operations first, newest first, then the others by
// end time, newest first; the ID breaks ties so rows never jump.
func sortOps(ops []Operation) []Operation {
	out := append([]Operation(nil), ops...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if running(a) != running(b) {
			return running(a)
		}
		ta, tb := endTime(a), endTime(b)
		if running(a) {
			ta, tb = a.Started, b.Started
		}
		if !ta.Equal(tb) {
			return ta.After(tb)
		}
		return a.ID < b.ID
	})
	return out
}

func (m Model) visible() []Operation {
	if m.filter == "" {
		return m.ops
	}
	needle := strings.ToLower(m.filter)
	var out []Operation
	for _, o := range m.ops {
		state, _ := m.state(o)
		hay := strings.ToLower(strings.Join([]string{what(o), on(o), who(o), state}, "\x00"))
		if strings.Contains(hay, needle) {
			out = append(out, o)
		}
	}
	return out
}

// selectedIndex is the selected record's row, or -1 when it is not shown.
// It follows the record's ID when rows reorder.
func (m Model) selectedIndex(rows []Operation) int {
	for i, o := range rows {
		if o.ID == m.selectedID {
			return i
		}
	}
	return -1
}

// record is the selected record, wherever the filter puts it.
func (m Model) record() (Operation, bool) {
	for _, o := range m.ops {
		if o.ID == m.selectedID {
			return o, true
		}
	}
	return Operation{}, false
}

// move is a key's new row: from the selected record, or from where it was
// when the record is gone.
func (m Model) move(rows []Operation, by int) int {
	if i := m.selectedIndex(rows); i >= 0 {
		return i + by
	}
	return m.selected
}

// refilter keeps a selected record the filter hides from staying selected;
// a record that left the list stays selected until a key picks another.
func (m *Model) refilter() {
	rows := m.visible()
	if _, ok := m.record(); ok && m.selectedIndex(rows) < 0 {
		m.selectRow(rows, m.selected)
	}
}

func (m *Model) selectRow(rows []Operation, i int) {
	m.selected = min(max(0, i), max(0, len(rows)-1))
	if len(rows) > 0 {
		m.selectedID = rows[m.selected].ID
	}
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case FrameMsg:
		m.frame, m.lost = msg.Frame, ""
		m.ops = sortOps(msg.Frame.Operations)
		m.loaded = true
		rows := m.visible()
		if m.selectedID == "" {
			m.selectRow(rows, 0)
		} else if i := m.selectedIndex(rows); i >= 0 {
			m.selected = i
		}
	case LostMsg:
		m.lost = "the controller is not answering; trying again"
		if msg.Err != nil {
			m.lost += " (" + msg.Err.Error() + ")"
		}
	case tick:
		m.spin++
		return m, next()
	case tea.KeyPressMsg:
		if m.filtering {
			return m.filterKey(msg)
		}
		rows := m.visible()
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "esc":
			// Esc clears a filter and never closes the view: q does.
			m.filter = ""
			m.refilter()
		case "up", "k":
			m.selectRow(rows, m.move(rows, -1))
		case "down", "j":
			m.selectRow(rows, m.move(rows, 1))
		case "home", "g":
			m.selectRow(rows, 0)
		case "end", "G":
			m.selectRow(rows, len(rows)-1)
		case "enter":
			m.details = !m.details
		case "/":
			m.filtering = true
		}
	}
	return m, nil
}

func (m Model) filterKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "enter":
		m.filtering = false
	case "esc":
		m.filtering, m.filter = false, ""
	case "backspace":
		if r := []rune(m.filter); len(r) > 0 {
			m.filter = string(r[:len(r)-1])
		}
	default:
		if msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper|tea.ModMeta) == 0 {
			m.filter += msg.Text
		}
	}
	m.refilter()
	return m, nil
}

// --- what a record says -------------------------------------------------------

// who started it: the host, or an operator box.
func who(o Operation) string {
	if o.Principal.Box == "" {
		return "host"
	}
	return "box " + o.Principal.Box
}

// what turns a method into the command people type: "box.start" is "box start".
func what(o Operation) string {
	if o.Method == "image.job" {
		return "image build"
	}
	return strings.ReplaceAll(o.Method, ".", " ")
}

// on is what the operation changes: its recorded scope, else the box its
// request named, else nothing.
func on(o Operation) string {
	var names []string
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			names = append(names, s)
		}
	}
	if o.Scope != nil {
		for _, r := range o.Scope.Writes {
			switch r.Kind {
			case controller.ResourceBox:
				add(r.Name)
			case controller.ResourceAccount:
				add("account " + r.Name)
			case controller.ResourceChat:
				add("chat")
			case controller.ResourceAudit:
				add("audit")
			case controller.ResourceImages:
				if r.Name != "" {
					add(r.Name) // the tag an image build names
				} else {
					add("images")
				}
			}
		}
	}
	if len(names) == 0 {
		add(o.Target)
	}
	switch {
	case len(names) == 0:
		return "—"
	case len(names) > 2:
		return names[0] + fmt.Sprintf(" +%d", len(names)-1)
	}
	return strings.Join(names, ", ")
}

func exitStatus(o Operation) int {
	if o.Completion != nil {
		return o.Completion.Status
	}
	return o.Status
}

func abandonedImage(o Operation) bool {
	return o.Image != nil && o.Image.PrivateVersion == 1 && !o.Image.AbandonedAt.IsZero() && o.Completion == nil
}

var spinner = []string{"◐", "◓", "◑", "◒"}

// state is the row's STATE text and colour, chosen from the record's typed
// facts only.
func (m Model) state(o Operation) (string, string) {
	now := m.opt.Now()
	took := " · " + duration(endTime(o).Sub(o.Started))
	switch {
	case o.NotStored:
		return "? not recorded", sgrYellow
	case abandonedImage(o):
		return "! abandoned", sgrYellow
	}
	switch o.State {
	case "pending":
		glyph := spinner[m.spin%len(spinner)]
		if o.EffectPhase == controller.EffectWaiting {
			return glyph + " preparing · " + duration(now.Sub(o.Started)), sgrCyan
		}
		return glyph + " running · " + duration(now.Sub(o.Started)), sgrCyan
	case "complete":
		if status := exitStatus(o); status != 0 {
			return fmt.Sprintf("✗ failed (exit %d)", status), sgrRed
		}
		return "✓ done" + took, sgrGreen
	case "recovered":
		if o.Recovery != nil {
			switch o.Recovery.Disposition {
			case controller.DispositionRecordedCompletion:
				if status := exitStatus(o); status != 0 {
					return fmt.Sprintf("✗ failed (exit %d) · recovered", status), sgrRed
				}
				return "✓ done · recovered", sgrGreen
			case controller.DispositionNotApplied:
				return "! interrupted · nothing was changed", sgrYellow
			case controller.DispositionApplied:
				if o.Verifier == controller.VerifierChatRevoke {
					return "! interrupted · revocation on disk", sgrYellow
				}
				return "! interrupted · account declaration on disk", sgrYellow
			}
		}
		return "! interrupted · outcome unknown", sgrYellow
	case "interrupted", "uncertain", "command-uncertain":
		return "! interrupted · outcome unknown", sgrYellow
	case "setup-complete":
		return "! interrupted after its setup", sgrYellow
	case "acknowledged":
		return "? acknowledged", sgrYellow
	}
	return "? " + o.State, sgrYellow
}

// steps is the selected record's timeline, from its typed facts and, for the
// host, the controller's own sentence.
func (m Model) steps(o Operation) []string { return m.stepsAt(o, 0) }

// stepsAt draws the steps for a panel width; a step longer than the panel
// continues on the next lines under its text, so no part of it is cut.
// Width 0 keeps one line per step.
func (m Model) stepsAt(o Operation, width int) []string {
	type step struct {
		at          time.Time
		style, text string
	}
	var items []step
	add := func(t time.Time, style, text string) { items = append(items, step{t, style, text}) }
	by := "asked by the host"
	if o.Principal.Box != "" {
		by = "asked by box " + o.Principal.Box + " (operator)"
	}
	add(o.Started, "", "accepted by the controller · "+by)
	if o.Image != nil && o.Image.Stage != "" {
		add(time.Time{}, "", "image stage: "+o.Image.Stage)
	}
	failedBeforePermission := o.EffectPhase == controller.EffectWaiting
	switch {
	case o.NotStored:
		add(time.Time{}, "", "no result was recorded for this execution; its result is in the controller log")
	case abandonedImage(o):
		add(o.Image.AbandonedAt, "", "abandoned: its slot is free; surviving build work may still use the machine")
	case o.State == "pending" && failedBeforePermission:
		add(time.Time{}, "", "The controller has yet to grant permission for the first change.")
	case o.State == "pending":
		add(m.opt.Now(), sgrCyan, "still running, "+duration(m.opt.Now().Sub(o.Started))+" so far")
	case o.State == "complete":
		if status := exitStatus(o); status != 0 {
			if failedBeforePermission {
				add(time.Time{}, "", "the controller never allowed it to change anything")
			}
			add(endTime(o), sgrRed, fmt.Sprintf("ended: failed (exit %d)", status))
		} else {
			add(endTime(o), "", "ended: done")
		}
	case o.State == "recovered" && o.Recovery != nil:
		switch o.Recovery.Disposition {
		case controller.DispositionRecordedCompletion:
			add(o.Recovery.At, "", "recovered from its completion record; its client never got the reply")
		case controller.DispositionNotApplied:
			add(o.Recovery.At, "", "it never received permission for its first effect")
		case controller.DispositionApplied:
			text := "the command's own result is unknown"
			if o.Verifier == controller.VerifierChatRevoke {
				text += "; whether the running chat server applied it is not established"
			}
			add(o.Recovery.At, "", text)
		default:
			add(o.Recovery.At, "", "its outcome is unknown")
		}
	case o.State == "setup-complete":
		add(time.Time{}, "", "nothing awaits review")
	case o.State == "acknowledged":
		add(time.Time{}, "", "this does not establish success")
	default:
		add(time.Time{}, "", "closed by the controller with no recorded result: no finish or exit is known")
	}
	if o.Explanation != "" {
		add(time.Time{}, sgrDim, "controller: "+o.Explanation)
	}
	if h := o.Historical; h != nil {
		// An earlier, unrelated use of this request ID: its own line, so its
		// result is never read as this operation's.
		earlier := Operation{Receipt: *h}
		state, _ := m.state(earlier)
		by := "the host"
		if h.Principal.Box != "" {
			by = "box " + h.Principal.Box
		}
		add(h.Started, sgrDim, "an earlier, unrelated use of this ID:")
		add(time.Time{}, sgrDim, what(earlier)+" · asked by "+by)
		add(time.Time{}, sgrDim, state)
	}
	// Times read as the clock today, and with their day before today.
	stampWidth := 8
	for _, it := range items {
		if !it.at.IsZero() {
			stampWidth = max(stampWidth, len(m.clock(it.at)))
		}
	}
	var lines []string
	for _, it := range items {
		stamp := strings.Repeat(" ", stampWidth)
		if !it.at.IsZero() {
			stamp = pad(m.clock(it.at), stampWidth)
		}
		lines = append(lines, m.wrapped("  "+m.paint(sgrDim, stamp)+"  ", stampWidth+4, it.style, it.text, width)...)
	}
	return lines
}

// clock is a record time as the view shows it: the time alone for today,
// with its day ("Nov 30 14:06") for an earlier day.
func (m Model) clock(t time.Time) string {
	lt, now := t.Local(), m.opt.Now().Local()
	if lt.Year() == now.Year() && lt.YearDay() == now.YearDay() {
		return lt.Format("15:04:05")
	}
	return lt.Format("Jan 02 15:04")
}

// --- drawing ---------------------------------------------------------------

const (
	sgrReset  = "\x1b[0m"
	sgrBold   = "\x1b[1m"
	sgrDim    = "\x1b[2m"
	sgrRev    = "\x1b[7m"
	sgrRed    = "\x1b[31m"
	sgrGreen  = "\x1b[32m"
	sgrYellow = "\x1b[33m"
	sgrBlue   = "\x1b[1;34m"
	sgrCyan   = "\x1b[36m"
	sgrMarker = "\x1b[38;5;214m"
)

func (m Model) paint(style, text string) string {
	if !m.opt.Color || style == "" {
		return text
	}
	return style + text + sgrReset
}

// duration is the picture's "4 m 02 s", "11 s", "7 m".
func duration(d time.Duration) string {
	d = max(0, d).Truncate(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		if s := int(d.Seconds()) % 60; s != 0 {
			return fmt.Sprintf("%d m %02d s", int(d.Minutes()), s)
		}
		return fmt.Sprintf("%d m", int(d.Minutes()))
	}
	return fmt.Sprintf("%d h %02d m", int(d.Hours()), int(d.Minutes())%60)
}

func pad(s string, n int) string {
	if n <= 0 {
		return ""
	}
	w := ansi.StringWidth(s)
	if w > n {
		return ansi.Truncate(s, n, "…")
	}
	return s + strings.Repeat(" ", n-w)
}

type columns struct{ when, what, on, by int }

// layout fits WHAT, ON and BY to their content and leaves STATE the rest. On
// a narrow terminal ON and BY give way before WHAT, so STATE keeps 29
// columns where it can (18 at the least).
func (m Model) layout(width int, rows []Operation) columns {
	c := columns{when: 8, what: len("WHAT"), on: len("ON"), by: len("BY")}
	for _, o := range rows {
		c.when = max(c.when, len(m.clock(o.Started)))
		c.what = max(c.what, ansi.StringWidth(what(o)))
		c.on = max(c.on, ansi.StringWidth(on(o)))
		c.by = max(c.by, ansi.StringWidth(who(o)))
	}
	c.what, c.on, c.by = min(c.what, 24), min(c.on, 18), min(c.by, 16)
	c.when += 2
	rest := max(0, width-2-c.when) // the marker and WHEN
	room := rest - 3 - max(18, min(29, rest-30))
	for _, step := range []struct {
		col   *int
		floor int
	}{{&c.on, 10}, {&c.by, 8}, {&c.what, 12}, {&c.on, 8}, {&c.what, 10}} {
		for c.what+c.on+c.by > room && *step.col > step.floor {
			*step.col--
		}
	}
	return c
}

func (m Model) row(o Operation, c columns, selected bool) string {
	stateText, stateStyle := m.state(o)
	when := pad(m.clock(o.Started), c.when)
	whatText := pad(what(o), c.what) + " "
	rest := pad(on(o), c.on) + " " + pad(who(o), c.by) + " "
	marker := "  "
	if selected {
		marker = m.paint(sgrMarker, "▸ ")
	}
	if selected || running(o) {
		whatText = m.paint(sgrBold, whatText)
	} else {
		when, rest = m.paint(sgrDim, when), m.paint(sgrDim, rest)
		whatText = m.paint(sgrDim, whatText)
	}
	return marker + when + whatText + rest + m.paint(stateStyle, stateText)
}

func (m Model) detail(o Operation, width int) []string {
	title := m.paint(sgrBold, "Steps of "+what(o)+" "+on(o))
	id := "id " + o.ID
	gap := width - ansi.StringWidth("Steps of "+what(o)+" "+on(o)) - ansi.StringWidth(id)
	if gap >= 3 {
		title += strings.Repeat(" ", gap) + m.paint(sgrDim, id)
	}
	lines := []string{m.paint(sgrDim, strings.Repeat("─", width)), title}
	lines = append(lines, m.stepsAt(o, width)...)
	if m.opt.Host {
		// The command stays whole, on its own line when the panel is narrow.
		command := "yoloctl space operation " + m.opt.Space + " " + o.ID
		if 2+ansi.StringWidth("full record: "+command) <= width {
			lines = append(lines, "  "+m.paint(sgrDim, "full record: "+command))
		} else {
			lines = append(lines, "  "+m.paint(sgrDim, "full record:"), "  "+m.paint(sgrDim, command))
		}
	}
	return lines
}

// wrapped is text after prefix (indent columns wide), continued on further
// lines under the text when it does not fit width; width 0 never wraps.
func (m Model) wrapped(prefix string, indent int, style, text string, width int) []string {
	parts := []string{text}
	if width > indent+8 {
		parts = strings.Split(ansi.Wrap(text, width-indent, ""), "\n")
	}
	out := []string{prefix + m.paint(style, parts[0])}
	for _, part := range parts[1:] {
		out = append(out, strings.Repeat(" ", indent)+m.paint(style, part))
	}
	return out
}

func (m Model) View() tea.View {
	width, height := max(20, m.width), max(8, m.height)
	lines := []string{m.paint(sgrBold, "ACTIVITY") + "  /  " + m.paint(sgrBold, m.opt.Space) + "   " +
		m.paint(sgrDim, "what the controller recorded: who, what, on what, how it ended")}
	if m.lost != "" {
		lines = append(lines, m.paint(sgrRed, "✗ "+m.lost))
	}
	if m.loaded && !m.frame.HistoryComplete {
		lines = append(lines, m.paint(sgrYellow, "! the durable history is unavailable now; only the known records are shown"))
	}
	if note := strings.TrimSpace(m.frame.Note); note != "" {
		for _, l := range strings.Split(note, "\n") {
			lines = append(lines, m.paint(sgrYellow, "! "+l))
		}
	}
	if _, ok := m.record(); !ok && m.selectedID != "" && m.loaded && !m.details {
		lines = append(lines, m.paint(sgrYellow, "! operation "+m.selectedID+" "+m.absence()))
	}
	lines = append(lines, "")
	rows := m.visible()
	c := m.layout(width, rows)
	lines = append(lines, m.paint(sgrDim, "  "+pad("WHEN", c.when)+pad("WHAT", c.what)+" "+pad("ON", c.on)+" "+pad("BY", c.by)+" STATE"))
	selected := m.selectedIndex(rows)
	var details []string
	if m.details && m.loaded && m.selectedID != "" {
		if o, ok := m.record(); ok {
			details = m.detail(o, width)
		} else {
			details = []string{m.paint(sgrDim, strings.Repeat("─", width)), m.paint(sgrBold, "Steps of operation "+m.selectedID)}
			details = append(details, m.wrapped("  ", 2, sgrYellow, "It "+m.absence()+".", width)...)
			details = append(details, "  "+m.paint(sgrDim, "↑↓ picks another operation."))
		}
	}
	switch {
	case !m.loaded:
		lines = append(lines, "  loading…")
	case len(rows) == 0 && m.filter != "":
		lines = append(lines, "  No operation matches "+m.filter+".")
	case len(rows) == 0:
		lines = append(lines, "  No operations recorded yet.")
	}
	room := max(1, height-len(lines)-len(details)-1)
	offset, anchor := 0, selected
	if anchor < 0 {
		// The selected record is gone: keep the table where it was, within
		// the rows there are now.
		anchor = min(m.selected, len(rows)-1)
	}
	if anchor >= room {
		offset = anchor - room + 1
	}
	for i := offset; i < len(rows) && i < offset+room; i++ {
		lines = append(lines, m.row(rows[i], c, i == selected))
	}
	for len(lines) < height-len(details)-1 {
		lines = append(lines, "")
	}
	lines = append(lines, details...)
	lines = append(lines, m.footer())
	if len(lines) > height {
		lines = append(lines[:height-1], lines[len(lines)-1])
	}
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], width, "…")
	}
	view := tea.NewView(strings.Join(lines, "\n"))
	view.AltScreen = true
	return view
}

// absence says why the selected record is not in the list.
func (m Model) absence() string {
	if !m.frame.HistoryComplete {
		return "is not among the known records; the durable history is unavailable now"
	}
	return "is not in the controller's list (running ones and up to 256 finished are kept)"
}

func (m Model) footer() string {
	key := func(k string) string { return m.paint(sgrBlue, k) }
	if m.filtering {
		return key("/") + " " + m.filter + "▏  " + m.paint(sgrDim, "Enter keep · Esc clear")
	}
	if m.filter != "" {
		return key("/") + " " + m.filter + " · " + key("Esc") + " clears · ↑↓ select · " + key("Enter") + " steps · " + key("q") + " close"
	}
	return "↑↓ select · " + key("Enter") + " steps · " + key("/") + " filter · " + key("q") + " close"
}
