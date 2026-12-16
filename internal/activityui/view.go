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
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/timefmt"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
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
	theme         spaceview.Theme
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
	return Model{
		opt: o, theme: spaceview.NewTheme(true, nil, nil), width: 100, height: 30,
		selectedID: o.Operation, details: o.Operation != "",
	}
}

func (m Model) Init() tea.Cmd {
	if m.opt.Color {
		return tea.Batch(tea.RequestBackgroundColor, next())
	}
	return next()
}

// next ticks the running durations and the spinner; it fetches nothing.
func next() tea.Cmd { return tea.Tick(time.Second, func(time.Time) tea.Msg { return tick{} }) }

func running(o Operation) bool { return o.State == "pending" }

func endTime(o Operation) time.Time {
	if t := recordedEndTime(o); !t.IsZero() {
		return t
	}
	return o.Started
}

func recordedEndTime(o Operation) time.Time {
	switch {
	case !o.Finished.IsZero():
		return o.Finished
	case o.Completion != nil && !o.Completion.At.IsZero():
		return o.Completion.At
	case o.Recovery != nil && !o.Recovery.At.IsZero():
		return o.Recovery.At
	}
	return time.Time{}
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
	case tea.BackgroundColorMsg:
		m.theme = spaceview.NewTheme(msg.IsDark(), msg.Color, nil)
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
	if o.Trigger != nil {
		return "trigger " + o.Trigger.Entry
	}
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

func abandonedImage(o Operation) bool {
	return o.Image != nil && o.Image.PrivateVersion == 1 && !o.Image.AbandonedAt.IsZero() && o.Completion == nil
}

var spinner = []string{"◐", "◓", "◑", "◒"}

// state is the row's STATE text and colour, chosen from the record's typed
// facts only.
func (m Model) state(o Operation) (string, spaceview.Color) {
	t := m.theme
	now := m.opt.Now()
	took := " · " + Duration(endTime(o).Sub(o.Started))
	switch {
	case o.NotStored:
		return "? not recorded", t.Warn
	case abandonedImage(o):
		return "! abandoned", t.Warn
	}
	switch o.State {
	case "pending":
		glyph := spinner[m.spin%len(spinner)]
		if o.EffectPhase == controller.EffectWaiting {
			return glyph + " preparing · " + Duration(now.Sub(o.Started)), t.Label
		}
		return glyph + " running · " + Duration(now.Sub(o.Started)), t.Label
	case "complete":
		if status := o.ExitStatus(); status != 0 {
			return fmt.Sprintf("✗ failed (exit %d)", status), t.Bad
		}
		return "✓ done" + took, t.OK
	case "recovered":
		if o.Recovery != nil {
			switch o.Recovery.Disposition {
			case controller.DispositionRecordedCompletion:
				if status := o.ExitStatus(); status != 0 {
					return fmt.Sprintf("✗ failed (exit %d) · recovered", status), t.Bad
				}
				return "✓ done · recovered", t.OK
			case controller.DispositionNotApplied:
				return "! interrupted · nothing was changed", t.Warn
			case controller.DispositionApplied:
				if o.Verifier == controller.VerifierChatRevoke {
					return "! interrupted · revocation on disk", t.Warn
				}
				return "! interrupted · account declaration on disk", t.Warn
			}
		}
		return "! interrupted · outcome unknown", t.Warn
	case "interrupted", "uncertain", "command-uncertain":
		return "! interrupted · outcome unknown", t.Warn
	case "setup-complete":
		return "! interrupted after its setup", t.Warn
	case "acknowledged":
		return "? acknowledged", t.Warn
	}
	return "? " + o.State, t.Warn
}

// steps is the selected record's timeline, from its typed facts and, for the
// host, the controller's own sentence.
func (m Model) steps(o Operation) []string { return m.stepsAt(o, 0) }

// stepsAt draws the steps for a panel width; a step longer than the panel
// continues on the next lines under its text, so no part of it is cut.
// Width 0 keeps one line per step.
func (m Model) stepsAt(o Operation, width int) []string {
	t := m.theme
	type step struct {
		at   time.Time
		ink  spaceview.Color
		text string
	}
	var items []step
	add := func(at time.Time, ink spaceview.Color, text string) { items = append(items, step{at, ink, text}) }
	by := "asked by the host"
	if o.Principal.Box != "" {
		by = "asked by box " + o.Principal.Box + " (operator)"
	}
	if trigger := o.Trigger; trigger != nil {
		label := "saved action"
		if trigger.Automatic {
			label = "action"
		}
		add(o.Started, 0, fmt.Sprintf("%s %s matched %s on box %s", label, trigger.Entry, trigger.Event, o.Target))
		if trigger.Origin != "" {
			add(time.Time{}, 0, "originating operation "+trigger.Origin)
		}
		for _, id := range trigger.ChildIDs {
			add(time.Time{}, 0, "child operation "+id)
		}
		outcome := trigger.Outcome
		if !trigger.Automatic {
			switch {
			case outcome.Refusal == controller.TriggerRecreateConfirmation:
				add(time.Time{}, t.Warn, "Recreate requires confirmation. Run it interactively or add --force to the saved command if it should run unattended.")
			case outcome.Refusal.Known():
				add(time.Time{}, t.Warn, outcome.Refusal.Error()+". Inspect the source box and its saved entry.")
			case outcome.Failure == "bind":
				add(time.Time{}, t.Warn, "Could not read the fields needed by this action. Check the saved entry in the source box declaration.")
			case outcome.Failure == "invoke":
				add(time.Time{}, t.Warn, "Could not invoke the saved action. Inspect its source box and entry.")
			case outcome.Recipe == "" && o.State == "complete" && o.Status != 0:
				inspection := "Inspect the source box’s saved entry."
				if len(trigger.ChildIDs) > 0 {
					inspection = "Inspect the child operations above and the source box’s saved entry."
				}
				add(time.Time{}, t.Warn, inspection)
			}
		}
		if outcome.Recipe != "" {
			text := "recipe outcome " + outcome.Recipe
			if outcome.Step != "" {
				text += " at " + outcome.Step
			}
			add(time.Time{}, 0, text)
			if outcome.LiteralReason != "" {
				literal := strings.Map(func(r rune) rune {
					if unicode.IsControl(r) {
						return ' '
					}
					return r
				}, outcome.LiteralReason)
				add(time.Time{}, 0, literal)
			}
		}
	} else {
		add(o.Started, 0, "accepted by the controller · "+by)
	}
	if o.Image != nil && o.Image.Stage != "" {
		add(time.Time{}, 0, "image stage: "+o.Image.Stage)
	}
	failedBeforePermission := o.EffectPhase == controller.EffectWaiting
	switch {
	case o.NotStored:
		add(time.Time{}, 0, "no result was recorded for this execution; its result is in the controller log")
	case abandonedImage(o):
		add(o.Image.AbandonedAt, 0, "abandoned: its slot is free; surviving build work may still use the machine")
	case o.State == "pending" && failedBeforePermission:
		add(time.Time{}, 0, "The controller has yet to grant permission for the first change.")
	case o.State == "pending":
		add(m.opt.Now(), t.Label, "still running, "+Duration(m.opt.Now().Sub(o.Started))+" so far")
	case o.State == "complete":
		if status := o.ExitStatus(); status != 0 {
			if failedBeforePermission {
				add(time.Time{}, 0, "the controller never allowed it to change anything")
			}
			add(endTime(o), t.Bad, fmt.Sprintf("ended: failed (exit %d)", status))
		} else {
			add(endTime(o), t.OK, "ended: done")
		}
	case o.State == "recovered" && o.Recovery != nil:
		switch o.Recovery.Disposition {
		case controller.DispositionRecordedCompletion:
			add(o.Recovery.At, 0, "recovered from its completion record; its client never got the reply")
		case controller.DispositionNotApplied:
			add(o.Recovery.At, 0, "it never received permission for its first effect")
		case controller.DispositionApplied:
			text := "the command's own result is unknown"
			if o.Verifier == controller.VerifierChatRevoke {
				text += "; whether the running chat server applied it is not established"
			}
			add(o.Recovery.At, 0, text)
		default:
			add(o.Recovery.At, 0, "its outcome is unknown")
		}
	case o.State == "setup-complete":
		add(time.Time{}, 0, "nothing awaits review")
	case o.State == "acknowledged":
		add(time.Time{}, 0, "this does not establish success")
	default:
		add(time.Time{}, 0, "closed by the controller with no recorded result: no finish or exit is known")
	}
	if o.Explanation != "" {
		add(time.Time{}, t.Dim, "controller: "+o.Explanation)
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
		add(h.Started, t.Dim, "an earlier, unrelated use of this ID:")
		add(time.Time{}, t.Dim, what(earlier)+" · asked by "+by)
		add(time.Time{}, t.Dim, state)
	}
	// Times read as the clock today, and with their day before today.
	stampWidth := 8
	for _, it := range items {
		if !it.at.IsZero() {
			stampWidth = max(stampWidth, ansi.StringWidth(m.clock(it.at)))
		}
	}
	var lines []string
	for _, it := range items {
		stamp := strings.Repeat(" ", stampWidth)
		if !it.at.IsZero() {
			stamp = pad(m.clock(it.at), stampWidth)
		}
		lines = append(lines, m.wrapped("  "+m.ink(t.Dim, stamp)+"  ", stampWidth+4, it.ink, it.text, width)...)
	}
	return lines
}

func (m Model) clock(t time.Time) string {
	return timefmt.ClockWithToday(t.Local(), m.opt.Now(), "15:04", "15:04:05")
}

// --- drawing ---------------------------------------------------------------

func (m Model) paint(style spaceview.Style, text string) string {
	if !m.opt.Color || style == (spaceview.Style{}) {
		return text
	}
	return spaceview.StyleText(text, style)
}

func (m Model) ink(color spaceview.Color, text string) string {
	return m.paint(spaceview.Style{FG: color}, text)
}

// Duration formats the picture's "4 m 02 s", "11 s", "7 m".
func Duration(d time.Duration) string {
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

type columns struct{ stamp, who, what, on int }

func (m Model) tableStamp(o Operation) string {
	stamp := o.Started
	if !running(o) {
		stamp = recordedEndTime(o)
	}
	if stamp.IsZero() {
		return "—"
	}
	return m.clock(stamp)
}

// layout fits WHO, WHAT and ON to their content and leaves STATE the rest. On
// a narrow terminal ON and WHO give way before WHAT, so STATE keeps 29
// columns where it can. At tight widths the other columns can shrink to
// their headings to leave room for the result.
func (m Model) layout(width int, rows []Operation) columns {
	c := columns{stamp: 8, who: len("WHO"), what: len("WHAT"), on: len("ON")}
	for _, o := range rows {
		c.stamp = max(c.stamp, ansi.StringWidth(m.tableStamp(o)))
		c.what = max(c.what, ansi.StringWidth(what(o)))
		c.on = max(c.on, ansi.StringWidth(on(o)))
		c.who = max(c.who, ansi.StringWidth(who(o)))
	}
	c.what, c.on, c.who = min(c.what, 24), min(c.on, 18), min(c.who, 16)
	c.stamp += 2
	rest := max(0, width-2-c.stamp) // the marker and time column
	// The gaps: two after WHO, so it does not read into WHAT, and one each
	// after WHAT and ON.
	room := rest - 4 - max(18, min(29, rest-30))
	for _, step := range []struct {
		col   *int
		floor int
	}{
		{&c.on, 10}, {&c.who, 8}, {&c.what, 12}, {&c.on, 8}, {&c.what, 10},
		{&c.on, len("ON")}, {&c.who, len("WHO")}, {&c.what, len("WHAT")},
	} {
		for c.what+c.on+c.who > room && *step.col > step.floor {
			*step.col--
		}
	}
	return c
}

func (m Model) row(o Operation, c columns, selected bool) string {
	t := m.theme
	stateText, stateInk := m.state(o)
	stamp := pad(m.tableStamp(o), c.stamp)
	whoText := pad(who(o), c.who) + "  "
	whatText := pad(what(o), c.what) + " "
	rest := pad(on(o), c.on) + " "
	marker := "  "
	if selected {
		marker = m.ink(t.Brand, "▸ ")
	}
	if selected || running(o) {
		whatText = m.paint(spaceview.Style{FG: t.Bright, Bold: true}, whatText)
	} else {
		stamp, whoText, rest = m.ink(t.Dim, stamp), m.ink(t.Dim, whoText), m.ink(t.Dim, rest)
		whatText = m.ink(t.Dim, whatText)
	}
	return marker + stamp + whoText + whatText + rest + m.ink(stateInk, stateText)
}

// table keeps the selected operation visible. Headers and the divider take
// screen lines, while selection and scrolling count only operation rows.
func (m Model) table(rows []Operation, width, room int) []string {
	c := m.layout(width, rows)
	header := func(stamp string) string {
		return m.ink(m.theme.Dim, "  "+pad(stamp, c.stamp)+pad("WHO", c.who)+"  "+pad("WHAT", c.what)+" "+pad("ON", c.on)+" STATE")
	}
	selected := m.selectedIndex(rows)
	anchor := selected
	if anchor < 0 {
		anchor = min(m.selected, len(rows)-1)
	}
	finished := sort.Search(len(rows), func(i int) bool { return !running(rows[i]) })
	// Reserve a header. If the selection crosses the boundary, also reserve
	// a divider and the second header, unless the viewport starts below them.
	offset := max(0, anchor-room+2)
	if offset < finished && anchor >= finished {
		offset = min(finished, max(offset, anchor-room+4))
	}

	stampLabel := "END"
	if offset < finished {
		stampLabel = "START"
	}
	lines := []string{header(stampLabel)}
	for i := offset; i < len(rows) && len(lines) < room; i++ {
		if i == finished && i != offset {
			if room-len(lines) < 3 {
				break
			}
			lines = append(lines, m.ink(m.theme.Frame, strings.Repeat("─", width)), header("END"))
		}
		lines = append(lines, m.row(rows[i], c, i == selected))
	}
	return lines
}

func (m Model) detail(o Operation, width int) []string {
	t := m.theme
	label := "Steps of " + what(o) + " " + on(o)
	title := m.paint(spaceview.Style{FG: t.Bright, Bold: true}, label)
	id := "id " + o.ID
	gap := width - ansi.StringWidth(label) - ansi.StringWidth(id)
	if gap >= 3 {
		title += strings.Repeat(" ", gap) + m.ink(t.Dim, id)
	}
	lines := []string{m.ink(t.Frame, strings.Repeat("─", width)), title}
	lines = append(lines, m.stepsAt(o, width)...)
	if m.opt.Host {
		// The command stays whole, on its own line when the panel is narrow.
		command := "yoloctl space operation " + m.opt.Space + " " + o.ID
		if 2+ansi.StringWidth("full record: "+command) <= width {
			lines = append(lines, "  "+m.ink(t.Dim, "full record: "+command))
		} else {
			lines = append(lines, "  "+m.ink(t.Dim, "full record:"), "  "+m.ink(t.Dim, command))
		}
	}
	return lines
}

// wrapped is text after prefix (indent columns wide), continued on further
// lines under the text when it does not fit width; width 0 never wraps.
func (m Model) wrapped(prefix string, indent int, ink spaceview.Color, text string, width int) []string {
	parts := []string{text}
	if width > indent+8 {
		parts = strings.Split(ansi.Wrap(text, width-indent, ""), "\n")
	}
	out := []string{prefix + m.ink(ink, parts[0])}
	for _, part := range parts[1:] {
		out = append(out, strings.Repeat(" ", indent)+m.ink(ink, part))
	}
	return out
}

func (m Model) View() tea.View {
	t := m.theme
	heading := spaceview.Style{FG: t.Bright, Bold: true}
	width, height := max(20, m.width), max(8, m.height)
	lines := []string{m.paint(spaceview.Style{FG: t.Brand, Bold: true}, "ACTIVITY") + "  /  " + m.paint(heading, m.opt.Space) + "   " +
		m.ink(t.Dim, "what the controller recorded: who, what, on what, how it ended")}
	if m.lost != "" {
		lines = append(lines, m.ink(t.Bad, "✗ "+m.lost))
	}
	if m.loaded && !m.frame.HistoryComplete {
		lines = append(lines, m.ink(t.Warn, "! the durable history is unavailable now; only the known records are shown"))
	}
	_, recorded := m.record()
	missing := !recorded && m.selectedID != "" && m.loaded && !m.details
	// Leave a separator, table headings, one result or empty row, and the footer.
	noteRoom := height - len(lines) - 4
	if missing {
		noteRoom--
	}
	lines = append(lines, m.noteRows(width, noteRoom)...)
	if missing {
		lines = append(lines, m.ink(t.Warn, "! operation "+m.selectedID+" "+m.absence()))
	}
	lines = append(lines, "")
	rows := m.visible()
	var details []string
	if m.details && m.loaded && m.selectedID != "" {
		if o, ok := m.record(); ok {
			details = m.detail(o, width)
		} else {
			details = []string{m.ink(t.Frame, strings.Repeat("─", width)), m.paint(heading, "Steps of operation "+m.selectedID)}
			details = append(details, m.wrapped("  ", 2, t.Warn, "It "+m.absence()+".", width)...)
			details = append(details, "  "+m.ink(t.Dim, "↑↓ picks another operation."))
		}
	}
	switch {
	case !m.loaded:
		lines = append(lines, "  loading…")
	case len(rows) == 0 && m.filter != "":
		lines = append(lines, "  No operation matches "+m.filter+".")
	case len(rows) == 0:
		lines = append(lines, "  No operations recorded yet.")
	default:
		room := max(2, height-len(lines)-len(details)-1)
		lines = append(lines, m.table(rows, width, room)...)
	}
	for len(lines) < height-len(details)-1 {
		lines = append(lines, "")
	}
	if detailRoom := max(0, height-len(lines)-1); len(details) > detailRoom {
		// Drop the divider first to keep another line of the timeline.
		details = details[1:]
		if len(details) > detailRoom {
			details = details[:detailRoom]
			if detailRoom > 0 {
				details[detailRoom-1] = m.ink(t.Dim, "  … more details")
			}
		}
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

// noteRows wraps the controller's summary above the table.
func (m Model) noteRows(width, room int) []string {
	note := strings.TrimSpace(m.frame.Note)
	if note == "" || room <= 0 {
		return nil
	}
	warn := m.theme.Warn
	prefix := m.ink(warn, "! ")
	var rows []string
	for _, line := range strings.Split(note, "\n") {
		rows = append(rows, m.wrapped(prefix, 2, warn, line, width)...)
	}
	if len(rows) > room {
		rows = rows[:room]
		rows[room-1] = ansi.Truncate(rows[room-1]+m.ink(warn, " …"), width, "…")
	}
	return rows
}

// absence says why the selected record is not in the list.
func (m Model) absence() string {
	if !m.frame.HistoryComplete {
		return "is not among the known records; the durable history is unavailable now"
	}
	return "is not in the controller's list (running ones and up to 256 finished are kept)"
}

func (m Model) footer() string {
	key := func(k string) string { return m.paint(spaceview.Style{FG: m.theme.Label, Bold: true}, k) }
	if m.filtering {
		return key("/") + " " + m.filter + "▏  " + m.ink(m.theme.Dim, "Enter keep · Esc clear")
	}
	if m.filter != "" {
		return key("/") + " " + m.filter + " · " + key("Esc") + " clears · ↑↓ select · " + key("Enter") + " steps · " + key("q") + " close"
	}
	return "↑↓ select · " + key("Enter") + " steps · " + key("/") + " filter · " + key("q") + " close"
}
