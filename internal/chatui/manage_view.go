package chatui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

// The Manage channels dialog: one overlay with pages. Rows open a page;
// buttons act. Every effect first shows a confirmation whose Cancel has
// focus, then runs its steps one at a time, reading the facts again after
// each.

type managePage int

const (
	manageList managePage = iota
	manageChannel
	manageArchived
	manageMember
	manageAddBox
	manageAddChannel
	manageConfirm
	manageTemplate
)

type manageState struct {
	snap    *ManageSnapshot
	problem string // the last read's failure
	page    managePage
	back    []managePage
	channel string // the channel a page is about
	box     string // the box a member page is about
	// focus is the focused button, -1 while the rows have it.
	focus  int
	name   *editor         // Add channel: the name being typed
	picked map[string]bool // Add channel and Restore: the boxes chosen
	run    *manageRun
	form   *templateForm // Create box from template
	// roles: each Team member's role words in channel (nil: not read),
	// answering the Team visit rolesVisit
	roles      map[string]string
	rolesErr   error
	rolesVisit int
	// drawn is the page last drawn, with its depth: a new page follows
	// its selection again after the wheel scrolled the previous one.
	drawn      managePage
	drawnDepth int
	// readPending is the notice shown while a fresh read blocks another action.
	readPending string
}

// manageRuns numbers the dialog's actions across close and reopen.
var manageRuns int

// manageRun is one confirmed action: its words, and its steps worked out
// from the facts after each one (next), or one fixed step.
type manageRun struct {
	id              int
	title, action   string
	lines           []string
	next            func(*ManageSnapshot) (ManageStep, bool)
	fixed           *ManageStep
	started         bool
	busy            bool
	done            map[string]bool // step kinds that succeeded: each runs once
	createdBoxID    string
	createdMemberID string
	results         []string
	finish          func(*ManageSnapshot) string // the closing line once nothing is left
}

func (m *Model) manageAvailable() bool { return m.opts.Manage.Read != nil && m.opts.Manage.Run != nil }

// openManage opens the dialog on its list and reads the facts.
func (m *Model) openManage() tea.Cmd {
	m.openOverlay(overlayState{kind: overlayManage, manage: &manageState{focus: -1}})
	return m.opts.Manage.Read()
}

func (ms *manageState) push(p managePage) {
	ms.back = append(ms.back, ms.page)
	ms.page, ms.focus = p, -1
}

func (ms *manageState) pop() bool {
	if len(ms.back) == 0 {
		return false
	}
	if ms.page == manageTemplate {
		ms.form = nil // its preview, if one arrives, is for a form now gone
	}
	ms.page, ms.back = ms.back[len(ms.back)-1], ms.back[:len(ms.back)-1]
	ms.focus, ms.run = -1, nil
	ms.settle()
	return true
}

// settle leaves pages whose target the facts no longer have (a purged
// channel, a destroyed box), back to the nearest page that still applies.
func (ms *manageState) settle() {
	for ms.snap != nil && ms.page != manageList && ms.page != manageConfirm && !ms.pageHolds() {
		if len(ms.back) == 0 {
			ms.page = manageList
			break
		}
		ms.page, ms.back = ms.back[len(ms.back)-1], ms.back[:len(ms.back)-1]
		ms.focus = -1
	}
}

func (ms *manageState) pageHolds() bool {
	c := ms.snap.channel(ms.channel)
	switch ms.page {
	case manageChannel, manageAddBox, manageTemplate:
		return c != nil && !c.Archived
	case manageArchived:
		return c != nil && c.Archived
	case manageMember:
		b := ms.snap.box(ms.box)
		return c != nil && !c.Archived && b != nil && b.Member != "" && slices.Contains(c.Members, b.Member)
	}
	return true
}

// openArchived opens an archived channel's page with its last readers
// picked, from either route (its row, or its name typed in Add channel).
func (ms *manageState) openArchived(c *ManagedChannel) {
	ms.channel = c.Name
	ms.picked = map[string]bool{}
	for _, id := range c.Members {
		if b := ms.snap.memberOf(id); b != nil {
			ms.picked[b.Name] = true
		}
	}
	ms.push(manageArchived)
}

// manageRows is the page's selectable rows: what each opens.
func (m *Model) manageRows() []string {
	ms := m.overlay.manage
	s := ms.snap
	if s == nil {
		return nil
	}
	var out []string
	switch ms.page {
	case manageList:
		for _, c := range s.Channels {
			if !c.Archived {
				out = append(out, c.Name)
			}
		}
		for _, c := range s.Channels {
			if c.Archived {
				out = append(out, c.Name)
			}
		}
	case manageChannel:
		if c := s.channel(ms.channel); c != nil {
			for _, id := range c.Members {
				if b := s.memberOf(id); b != nil {
					out = append(out, b.Name)
				}
			}
		}
	case manageAddBox:
		c := s.channel(ms.channel)
		for _, b := range s.Boxes {
			if c == nil {
				continue
			}
			if s.LiveAccess && c.Access != nil {
				if c.Access.Unavailable == "" && c.Access.Joined[b.Member] == 0 {
					out = append(out, b.Name)
				}
			} else if b.Member == "" || !slices.Contains(c.Members, b.Member) {
				out = append(out, b.Name)
			}
		}
	case manageAddChannel, manageArchived:
		// Readers must be in the room already: enrolling is its own
		// choice (it grants #space), made with Add box.
		for _, b := range s.Boxes {
			if b.Member != "" && b.MemberBox == b.ID {
				out = append(out, b.Name)
			}
		}
	}
	return out
}

// manageButtons is the page's buttons, Cancel or Back first.
func (m *Model) manageButtons() []string {
	ms := m.overlay.manage
	switch ms.page {
	case manageList:
		if ms.snap != nil && ms.snap.Pending != nil {
			return []string{"Close"}
		}
		return []string{"Close", "+ Add channel…"}
	case manageTemplate:
		return []string{"Back", "Preview…"}
	case manageChannel:
		b := []string{"Back", "Add box…"}
		if m.templatesAvailable() {
			b = append(b, "Create box from template…")
		}
		if c := ms.snap.channel(ms.channel); c != nil && !c.Protected && ms.snap.Pending == nil {
			b = append(b, "Archive "+c.Name+"…")
		}
		if c := ms.snap.channel(ms.channel); c != nil && c.Access != nil && c.Access.Unavailable == "" {
			if c.Access.Mode == "open" {
				b = append(b, "Close and keep joined accounts…")
			} else {
				b = append(b, "Open to room…")
			}
		}
		return b
	case manageArchived:
		if ms.snap.Pending != nil {
			return []string{"Back"}
		}
		return []string{"Back", "Restore…", "Purge history…"}
	case manageMember:
		b := []string{"Back"}
		c := ms.snap.channel(ms.channel)
		if c != nil && (c.Access == nil || c.Access.Mode == "closed" && c.Access.Unavailable == "") {
			b = append(b, "Remove from "+ms.channel+"…")
		}
		if x := ms.snap.box(ms.box); x != nil {
			if !x.Running {
				b = append(b, "Start "+x.Name+"…")
			}
		}
		return append(b, "Destroy box…")
	case manageAddBox, manageAddChannel:
		return []string{"Back", "Review…"}
	case manageConfirm:
		r := ms.run
		if r.started && !r.busy {
			return []string{"Close"}
		}
		if r.busy {
			return nil
		}
		return []string{"Cancel", r.action}
	}
	return nil
}

func (m *Model) manageKey(k tea.KeyPressMsg, key string) tea.Cmd {
	o := m.overlay
	ms := o.manage
	o.followSelection = true // the keyboard brings its highlight into view
	if ms.page == manageTemplate && m.templateKey(k, key) {
		return nil
	}
	if ms.page == manageAddChannel && ms.focus < 0 && ms.name != nil && o.index == 0 {
		// The name field is the first row: text goes there.
		if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && key != "space" {
			_ = ms.name.insert(strings.ToLower(k.Text))
			return nil
		}
		if key == "backspace" {
			_ = ms.name.replace(ms.name.previous(), ms.name.cursor, "")
			return nil
		}
	}
	if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && key != "space" {
		return nil
	}
	if k.IsRepeat && (key == "enter" || key == "space") {
		return nil // a held key acts on nothing
	}
	buttons := m.manageButtons()
	rows := m.manageRows()
	if ms.page == manageAddChannel {
		rows = append([]string{"name"}, rows...)
	}
	if ms.page == manageTemplate && ms.form != nil {
		rows = make([]string, 2+len(ms.form.templates))
	}
	if ms.page == manageConfirm {
		// The confirmation scrolls; the buttons keep their focus.
		page := max(m.layout.bodyHeight-8, 1)
		switch key {
		case "up":
			o.scroll = max(o.scroll-1, 0)
			return nil
		case "down":
			o.scroll++
			return nil
		case "pgup":
			o.scroll = max(o.scroll-page, 0)
			return nil
		case "pgdown":
			o.scroll += page
			return nil
		case "home":
			o.scroll = 0
			return nil
		case "end":
			o.scroll = 1 << 20 // clamped when drawn
			return nil
		}
	}
	switch key {
	case "esc", "ctrl+c":
		if ms.run != nil && ms.run.busy {
			return nil // a running step finishes and reports
		}
		if !ms.pop() {
			m.overlay = nil
		}
	case "up":
		if ms.focus >= 0 && len(rows) > 0 {
			ms.focus = -1
		} else {
			o.index = max(o.index-1, 0)
		}
	case "down":
		o.index = min(o.index+1, max(len(rows)-1, 0))
	case "tab", "right":
		if len(buttons) > 0 {
			ms.focus = (ms.focus + 1) % len(buttons)
		}
	case "shift+tab", "left":
		if len(buttons) > 0 {
			ms.focus = (ms.focus - 1 + len(buttons)) % len(buttons)
		}
	case "space":
		if (ms.page == manageAddChannel || ms.page == manageArchived) && ms.focus < 0 {
			m.manageToggle(o.index)
		}
	case "enter":
		return m.manageActivate(-1)
	}
	return nil
}

// manageToggle picks or unpicks the box on row i of a roster page.
func (m *Model) manageToggle(i int) {
	ms := m.overlay.manage
	rows := m.manageRows()
	if ms.page == manageAddChannel {
		i--
	}
	if i < 0 || i >= len(rows) {
		return
	}
	if ms.picked == nil {
		ms.picked = map[string]bool{}
	}
	ms.picked[rows[i]] = !ms.picked[rows[i]]
}

// manageActivate runs button (or, for -1, the focused button or the
// selected row).
func (m *Model) manageActivate(button int) tea.Cmd {
	o := m.overlay
	ms := o.manage
	if ms.readPending != "" || ms.snap == nil {
		if button == 0 || button < 0 && ms.focus <= 0 {
			if !ms.pop() {
				m.overlay = nil
			}
		}
		return nil
	}
	if button < 0 {
		button = ms.focus
	}
	if button < 0 {
		return m.manageOpenRow(o.index)
	}
	buttons := m.manageButtons()
	if button >= len(buttons) {
		return nil
	}
	label := buttons[button]
	if ms.page == manageConfirm && ms.run != nil && !ms.run.started && label == ms.run.action {
		return m.manageStart()
	}
	if button == 0 {
		switch label {
		case "Close":
			if ms.page == manageConfirm && ms.run != nil {
				ms.pop()
				return nil
			}
			m.overlay = nil
		case "Back", "Cancel":
			ms.pop()
		}
		return nil
	}
	return m.manageButton(label)
}

func (m *Model) manageOpenRow(i int) tea.Cmd {
	ms := m.overlay.manage
	rows := m.manageRows()
	switch ms.page {
	case manageList:
		if i < len(rows) {
			ms.channel = rows[i]
			if c := ms.snap.channel(rows[i]); c != nil && c.Archived {
				ms.openArchived(c)
			} else {
				ms.push(manageChannel)
				m.overlay.index = 0
				return m.readRoles()
			}
			m.overlay.index = 0
		}
	case manageChannel:
		if i < len(rows) {
			ms.box = rows[i]
			ms.push(manageMember)
		}
	case manageAddBox:
		if i < len(rows) {
			ms.box = rows[i]
			return m.manageButton("Review…")
		}
	case manageAddChannel, manageArchived:
		m.manageToggle(i)
	case manageTemplate:
		if f := ms.form; f != nil && i >= 2 && i-2 < len(f.templates) {
			f.pick, f.preview, f.asked = i-2, nil, nil
		}
	}
	return nil
}

func (m *Model) manageButton(label string) tea.Cmd {
	ms := m.overlay.manage
	s := ms.snap
	if !ms.pageHolds() {
		ms.settle()
		return nil
	}
	switch {
	case label == "+ Add channel…":
		ms.name, ms.picked = &editor{limit: 64}, map[string]bool{}
		ms.push(manageAddChannel)
		m.overlay.index = 0
	case label == "Create box from template…":
		return m.openTemplateForm()
	case label == "Preview…":
		return m.templatePreviewAsk()
	case label == "Add box…":
		ms.box = ""
		ms.push(manageAddBox)
		m.overlay.index = 0
	case label == "Review…" && ms.page == manageAddBox:
		rows := m.manageRows()
		if m.overlay.index >= len(rows) {
			return nil
		}
		ms.box = rows[m.overlay.index] // the highlighted box, never an earlier pick
		m.confirmAddBox(ms.box, ms.channel)
	case label == "Review…" && ms.page == manageAddChannel:
		m.confirmCreateChannel()
	case label == "Open to room…" || label == "Close and keep joined accounts…":
		m.confirmChannelAccessMode(label == "Close and keep joined accounts…")
	case strings.HasPrefix(label, "Archive "):
		c := s.channel(ms.channel)
		m.confirmFixed("Archive "+c.Name+"?", "Archive "+c.Name, []string{
			"New messages to " + c.Name + " are refused from now on. Its history, pins and files are kept, and the name stays reserved.",
			"Restore brings the same conversation back for the readers you choose.",
		}, ManageStep{Kind: ManageArchive, Channel: c.Name, ChannelID: c.ID, Room: s.Room, Generation: s.Generation})
	case label == "Restore…":
		m.confirmRestore()
	case label == "Purge history…":
		c := s.channel(ms.channel)
		m.confirmFixed("Purge "+c.Name+"?", "Purge "+c.Name, []string{
			"Permanently removes channel " + c.Name + " (" + c.ID + "): its history, pins and published files. This cannot be undone.",
			"The name becomes free; a channel made later with it starts a new conversation.",
		}, ManageStep{Kind: ManagePurge, Channel: c.Name, ChannelID: c.ID, Room: s.Room, Generation: s.Generation})
	case strings.HasPrefix(label, "Remove from "):
		b, c := s.box(ms.box), s.channel(ms.channel)
		others := m.otherChannels(b, c)
		lines := []string{"Removes " + b.Name + "'s access to " + c.Name + " and disconnects it there. The box keeps running and keeps its room enrollment."}
		if len(others) > 0 {
			lines = append(lines, "It stays in "+strings.Join(others, ", ")+".")
		}
		m.confirmFixed("Remove "+b.Name+" from "+c.Name+"?", "Remove", lines,
			ManageStep{Kind: ManageRemove, Box: b.Name, BoxID: b.ID, Channel: c.Name, ChannelID: c.ID, Room: s.Room, Generation: s.Generation})
	case strings.HasPrefix(label, "Start "):
		b := s.box(ms.box)
		lines := []string{
			"Starts " + b.Name + " without attaching. A first start builds its image if needed and creates its container.",
			"On an agent box, this also tries to start the agent unattended. It can use the account, consume quota and run session triggers.",
		}
		if b.Privileged {
			lines = append(lines, spaceview.PrivilegedStartWarning)
		}
		m.confirmFixed("Start "+b.Name+"?", "Start "+b.Name, lines,
			ManageStep{Kind: ManageStart, Box: b.Name, BoxID: b.ID, Privileged: b.Privileged, Room: s.Room, Generation: s.Generation})
	case label == "Destroy box…":
		b := s.box(ms.box)
		m.confirmDestroy(b)
	}
	return nil
}

// otherChannels are the active channels other than c that b can read.
func (m *Model) otherChannels(b *ManagedBox, c *ManagedChannel) []string {
	var out []string
	for _, x := range m.overlay.manage.snap.Channels {
		if !x.Archived && x.ID != c.ID && b.Member != "" && slices.Contains(x.Members, b.Member) {
			out = append(out, x.Name)
		}
	}
	return out
}

func (m *Model) confirmFixed(title, action string, lines []string, step ManageStep) {
	ms := m.overlay.manage
	step = ms.snap.bindAccess(step)
	ms.run = &manageRun{title: title, action: action, lines: lines, fixed: &step}
	ms.push(manageConfirm)
	ms.focus = 0 // Cancel
}

func (m *Model) confirmAddBox(box, channel string) {
	ms := m.overlay.manage
	s := ms.snap
	b, c := s.box(box), s.channel(channel)
	if b == nil || c == nil {
		return
	}
	if s.LiveAccess {
		if b.Member == "" && !b.ChatEnrollReady {
			if b.ChatEnrollRemedy != "" {
				ms.problem = b.ChatEnrollRemedy
			} else {
				ms.problem = "Current access unavailable. The reviewed box declaration could not be verified."
			}
			return
		}
		step, ok := s.nextAddStep(box, channel)
		if !ok {
			return
		}
		if b.Member == "" {
			lines := []string{"Enroll " + b.Name + ", then invite it to " + c.Name + ". This grants access to retained history. All room accounts can read open channels."}
			m.confirmFixed("Enroll "+b.Name+" and invite it to "+c.Name+"?", "Enroll and invite", lines, step)
		} else {
			m.confirmFixed("Invite "+b.Name+" to "+c.Name+"?", "Invite", []string{"Grant access to retained history and invite the box. An invitation applied after removal restores access."}, step)
		}
		return
	}
	var lines []string
	if b.Member == "" {
		lines = append(lines, b.Name+" is not in the room yet: it is enrolled first, which also gives it #space.")
	}
	lines = append(lines, b.Name+" can then read and write "+c.Name+", including its history.")
	if others := m.otherChannels(b, c); len(others) > 0 {
		lines = append(lines, "It is already in "+strings.Join(others, ", ")+".")
	}
	if b.SpaceOperator {
		lines = append(lines, b.Name+" holds the space operator capability.")
	}
	// The run is bound to the declaration the person confirmed: a box
	// replaced by name between steps gets no further step.
	bound := manageBinding{room: s.Room, channel: c.ID, box: b.ID}
	ms.run = &manageRun{title: "Add " + b.Name + " to " + c.Name + "?", action: "Add " + b.Name, lines: lines,
		next: func(s *ManageSnapshot) (ManageStep, bool) {
			if bound.moved(s, box, channel) != "" {
				return ManageStep{}, false
			}
			return s.nextAddStep(box, channel)
		},
		finish: func(s *ManageSnapshot) string {
			if why := bound.moved(s, box, channel); why != "" {
				return why + " Nothing more was run."
			}
			return addWords(s, box, channel)
		}}
	ms.push(manageConfirm)
	ms.focus = 0
}

// addWords is the closing line of an add, from the facts.
func addWords(s *ManageSnapshot, box, channel string) string {
	switch s.addProgress(box, channel) {
	case addDone:
		return box + " is in " + channel + "."
	case addUnapplied:
		return box + " is added to " + channel + "; the server has not applied it yet."
	case addAdd:
		return box + " was added, but " + channel + " no longer lists it: someone changed it since. Add it again if you still want it there."
	case addMismatch:
		return box + "'s room membership names another declaration. Nothing more was run."
	case addNoChannel:
		return channel + " is no longer active. Nothing more was run."
	case addMissing:
		return box + " no longer exists. Nothing more was run."
	}
	return "Nothing more to run."
}

func (m *Model) confirmCreateChannel() {
	ms := m.overlay.manage
	s := ms.snap
	name := "#" + strings.TrimPrefix(ms.name.text, "#")
	if c := s.channel(name); c != nil {
		if c.Archived {
			ms.openArchived(c) // a reserved archived name: restore it instead
		}
		return
	}
	members := m.pickedBoxes()
	who := "only you"
	if len(members) > 0 {
		who = "you and " + strings.Join(members, ", ")
	}
	ms.run = &manageRun{title: "Create " + name + "?", action: "Create " + name, lines: []string{"Creates " + name + ". Who can read it: " + who + "."},
		fixed: manageStepPointer(s.bindAccess(ManageStep{Kind: ManageCreateChannel, Channel: name, Members: members, Room: s.Room, Generation: s.Generation}))}
	ms.push(manageConfirm)
	ms.focus = 0
}

func manageStepPointer(step ManageStep) *ManageStep { return &step }

func (m *Model) confirmRestore() {
	ms := m.overlay.manage
	s := ms.snap
	c := s.channel(ms.channel)
	members := m.pickedBoxes()
	who := "only you"
	if len(members) > 0 {
		who = "you and " + strings.Join(members, ", ")
	}
	ms.run = &manageRun{title: "Restore " + c.Name + "?", action: "Restore " + c.Name, lines: []string{
		"Restores " + c.Name + " with its whole history, pins and files.",
		"Who will read all of it: " + who + ".",
	}, fixed: manageStepPointer(s.bindAccess(ManageStep{Kind: ManageRestore, Channel: c.Name, ChannelID: c.ID, Members: members, Room: s.Room, Generation: s.Generation}))}
	ms.push(manageConfirm)
	ms.focus = 0
}

func (m *Model) confirmDestroy(b *ManagedBox) {
	ms := m.overlay.manage
	s := ms.snap
	var in, leads []string
	for _, c := range s.Channels {
		if b.Member != "" && slices.Contains(c.Members, b.Member) {
			in = append(in, c.Name)
			if ok, _ := s.Coordinator(&c, b.Member); ok && !s.otherCoordinator(&c, b.Member) {
				leads = append(leads, c.Name)
			}
		}
	}
	lines := []string{"Destroys " + b.Name + ": its container and runtime, its separate cache, its declaration and its chat membership."}
	if len(in) > 0 {
		lines = append(lines, "It leaves "+strings.Join(in, ", ")+".")
	}
	if len(leads) > 0 {
		lines = append(lines, strings.Join(leads, ", ")+" will have no coordinator.")
	}
	lines = append(lines, "Files kept only inside the container are lost. Host workdirs survive.")
	m.confirmFixed("Destroy "+b.Name+"?", "Destroy "+b.Name, lines,
		ManageStep{Kind: ManageDestroy, Box: b.Name, BoxID: b.ID, Room: s.Room, Generation: s.Generation})
}

func (m *Model) pickedBoxes() []string {
	ms := m.overlay.manage
	var out []string
	for _, b := range ms.snap.Boxes {
		if ms.picked[b.Name] {
			out = append(out, b.Name)
		}
	}
	return out
}

// manageStart runs the confirmed action's first step.
func (m *Model) manageStart() tea.Cmd {
	r := m.overlay.manage.run
	manageRuns++
	r.id, r.started = manageRuns, true
	return m.manageStep()
}

// manageStep runs the run's next step, or closes it when none is left.
func (m *Model) manageStep() tea.Cmd {
	ms := m.overlay.manage
	r := ms.run
	var step ManageStep
	switch {
	case r.fixed != nil && len(r.results) == 0:
		step = *r.fixed
	case r.next != nil:
		var ok bool
		if step, ok = r.next(ms.snap); ok && r.done[step.Kind] {
			// It succeeded already; a later change by someone else is shown,
			// not undone again.
			ok = false
		}
		if !ok {
			r.busy = false
			if r.finish != nil {
				r.results = append(r.results, r.finish(ms.snap))
			}
			return nil
		}
	default:
		r.busy = false
		return nil
	}
	r.busy = true
	step.Run = r.id
	return m.opts.Manage.Run(step)
}

// manageResult takes one step's outcome.
func (m *Model) manageResult(msg ManageResultMsg) tea.Cmd {
	o := m.overlay
	if o == nil || o.kind != overlayManage || o.manage.run == nil || !o.manage.run.busy || o.manage.run.id != msg.Step.Run {
		return nil // a reply for another action (one closed since) changes nothing here
	}
	ms := o.manage
	r := ms.run
	if msg.Snapshot != nil {
		ms.snap = msg.Snapshot
	}
	r.results = append(r.results, msg.Outcome...)
	if msg.RefreshError != nil {
		r.results = append(r.results, "Current access unavailable. "+msg.RefreshError.Error())
	}
	switch msg.State {
	case ManagePartial:
		r.busy = false
		if msg.Err != nil {
			r.results = append(r.results, msg.Err.Error())
		}
		return nil
	case ManageDone:
		if msg.Step.Kind == ManageCreateBox {
			r.createdBoxID = msg.CreatedBoxID
			r.createdMemberID = msg.CreatedMemberID
		}
		if r.done == nil {
			r.done = map[string]bool{}
		}
		r.done[msg.Step.Kind] = true
		if len(msg.Outcome) == 0 {
			r.results = append(r.results, stepWords(msg.Step)+": done")
		}
		if msg.Snapshot == nil {
			r.busy = false
			if msg.RefreshAttempted && msg.Step.LiveAccess {
				return nil
			}
			ms.readPending = "An outcome is unknown; reading the facts again before anything else runs."
			r.results = append(r.results, "The facts could not be read again; nothing more runs until they are.")
			return m.opts.Manage.Read()
		}
		return m.manageStep()
	case ManageUncertain:
		r.busy = false
		if msg.Step.LiveAccess && msg.RefreshAttempted {
			if msg.Err != nil {
				r.results = append(r.results, msg.Err.Error())
			}
			return nil
		}
		switch msg.Step.Kind {
		case ManageStart:
			diagnostic := "failed"
			if msg.Err != nil {
				diagnostic = msg.Err.Error()
			}
			r.results = append(r.results, stepWords(msg.Step)+": "+diagnostic,
				"Reading the current box state. Start will not run again automatically.")
			ms.readPending = "Waiting for the latest box state before another action can run."
		default:
			r.results = append(r.results, stepWords(msg.Step)+": outcome unknown (the reply was lost). Reading what happened; nothing is run again.")
			ms.readPending = "An outcome is unknown; reading the facts again before anything else runs."
		}
		return m.opts.Manage.Read()
	default:
		r.busy = false
		why := "refused"
		if msg.Err != nil {
			why = msg.Err.Error()
		}
		r.results = append(r.results, stepWords(msg.Step)+": "+why)
		if msg.Step.Kind == ManageStart {
			// The box may have changed since the dialog was drawn.
			ms.readPending = "Waiting for the latest box state before another action can run."
			return m.opts.Manage.Read()
		}
	}
	return nil
}

// manageSnapshot takes a fresh read.
func (m *Model) manageSnapshot(msg ManageSnapshotMsg) {
	o := m.overlay
	if o == nil || o.kind != overlayManage {
		return
	}
	ms := o.manage
	if msg.Err != nil || msg.Snapshot == nil {
		ms.problem = "Channels could not be read"
		if msg.Err != nil {
			ms.problem += ": " + msg.Err.Error()
		}
		return
	}
	ms.snap, ms.problem, ms.readPending = msg.Snapshot, "", ""
	ms.settle()
}

func stepWords(s ManageStep) string {
	switch s.Kind {
	case ManageCreateChannel:
		return "Create " + s.Channel
	case ManageArchive:
		return "Archive " + s.Channel
	case ManageRestore:
		return "Restore " + s.Channel
	case ManagePurge:
		return "Purge " + s.Channel
	case ManageEnroll:
		return "Enroll " + s.Box
	case ManageAdd:
		return "Add " + s.Box + " to " + s.Channel
	case ManageRemove:
		return "Remove " + s.Box + " from " + s.Channel
	case ManageStart:
		return "Start " + s.Box
	case ManageDestroy:
		return "Destroy " + s.Box
	case ManageCreateBox:
		return "Create " + s.Box + " from " + s.Template
	}
	return s.Kind
}

// manageView is the page's title, rows (with the row each selectable line
// opens), buttons and hint.
func (m *Model) manageView(inner int) (title string, rows []string, items []int, buttons []string, hint string) {
	o := m.overlay
	ms := o.manage
	t := m.theme
	text := spaceview.Style{FG: t.Text}
	dim := spaceview.Style{FG: t.Dim}
	marker := func(i int) string {
		if i == o.index && ms.focus < 0 {
			return spaceview.StyleText("› ", spaceview.Style{FG: t.Brand, Bold: true})
		}
		return "  "
	}
	note := func(s string) {
		for _, l := range wrapText(m.widthMethod, s, inner, dim) {
			rows, items = append(rows, l), append(items, -1)
		}
	}
	say := func(s string, st spaceview.Style) {
		for _, l := range wrapText(m.widthMethod, s, inner, st) {
			rows, items = append(rows, l), append(items, -1)
		}
	}
	buttons = m.manageButtons()
	hint = "↑↓ choose · Enter open · Tab buttons"
	s := ms.snap
	if s == nil {
		title = "Manage channels"
		if ms.problem != "" {
			say(ms.problem, text)
		} else {
			say("Reading channels…", dim)
		}
		return title, rows, items, []string{"Close"}, "Esc closes"
	}
	if ms.readPending != "" {
		note(ms.readPending)
	}
	if p := s.Pending; p != nil {
		say("The "+p.Action+" of "+p.Name+" ("+p.ChannelID+") is unfinished. Run chat ensure to finish it; channels cannot be added, archived, restored or purged until then.", spaceview.Style{FG: t.Capability})
	}
	sel := 0
	// row is one selectable row: its label, then its detail, wrapped under
	// the detail column so every word of it stays readable.
	const detailColumn = 20 // the marker and the label
	row := func(label, detail string) {
		head := marker(sel) + spaceview.StyleText(fitPlain(m.widthMethod, label, detailColumn-2), spaceview.Style{FG: t.Room, Bold: true})
		lines := detailLines(m.widthMethod, detail, max(inner-detailColumn, 1), dim)
		if len(lines) == 0 {
			lines = []string{""}
		}
		for i, l := range lines {
			if i > 0 {
				head = strings.Repeat(" ", detailColumn)
			}
			rows, items = append(rows, head+l), append(items, sel)
		}
		sel++
	}
	// field is a selectable row whose value is already styled (an input
	// field): drawn as it is, never wrapped.
	field := func(label, value string) {
		rows, items = append(rows, marker(sel)+spaceview.StyleText(fitPlain(m.widthMethod, label, detailColumn-2), spaceview.Style{FG: t.Room, Bold: true})+value), append(items, sel)
		sel++
	}
	// option is a selectable row whose label is read in full: it wraps
	// across the dialog instead of being cut at the label column.
	option := func(label string) {
		for i, l := range wrapText(m.widthMethod, label, max(inner-2, 1), spaceview.Style{FG: t.Room, Bold: true}) {
			head := marker(sel)
			if i > 0 {
				head = "  "
			}
			rows, items = append(rows, head+l), append(items, sel)
		}
		sel++
	}
	check := func(name string) string {
		if ms.picked[name] {
			return "[x] "
		}
		return "[ ] "
	}
	switch ms.page {
	case manageList:
		title = "Manage channels"
		archived := false
		for _, c := range s.Channels {
			if !c.Archived {
				if c.Access == nil {
					row(c.Name, fmt.Sprintf("%d members", len(c.Members)))
				} else if c.Access.Unavailable != "" {
					row(c.Name, "Current access unavailable")
				} else if c.Access.Mode == "open" {
					row(c.Name, "Open")
				} else {
					row(c.Name, "Restricted")
				}
			}
		}
		for _, c := range s.Channels {
			if c.Archived {
				if !archived {
					say("Archived", spaceview.Style{FG: t.Dim, Bold: true})
					archived = true
				}
				if s.LiveAccess {
					row(c.Name, "archived")
				} else {
					row(c.Name, "archived · "+fmt.Sprintf("%d readers", len(c.Members)))
				}
			}
		}
	case manageChannel:
		c := s.channel(ms.channel)
		title = ms.channel + " · Team"
		if c == nil {
			say(ms.channel+" is no longer active.", text)
			break
		}
		if c.Access != nil {
			switch {
			case c.Access.Unavailable != "":
				note("Current access unavailable. " + c.Access.Unavailable)
			case c.Access.Mode == "open":
				note("Open")
			default:
				note("Restricted")
			}
			var operators []string
			for _, id := range c.Operators {
				if name := s.Readers[id]; name != "" {
					operators = append(operators, name)
				}
			}
			slices.Sort(operators)
			if len(operators) != 0 {
				note("Eligible operators · " + strings.Join(operators, ", "))
			}
		}
		for _, id := range c.Members {
			b := s.memberOf(id)
			if b == nil {
				continue
			}
			var d []string
			if c.Access == nil {
				if ok, half := s.Coordinator(c, id); ok {
					d = append(d, "coordinator")
				} else if half != "" {
					d = append(d, half)
				}
			}
			if c.Access != nil {
				if sessions := c.Access.Joined[id]; sessions > 0 {
					d = append(d, fmt.Sprintf("Joined · %d sessions", sessions))
				}
				d = append(d, fmt.Sprintf("Granted · %t", c.Access.Grants[id]))
				if c.Access.Pending[id] {
					d = append(d, "Invitation pending")
				}
				if c.Access.Grants[id] && c.Access.Joined[id] == 0 {
					d = append(d, "Granted, not joined · Invite")
				}
			} else {
				d = append(d, m.joinedWord(c.Name, b))
			}
			if r, ok := ms.roles[b.Name]; ok && r != "" {
				d = append(d, r)
			}
			if others := m.otherChannels(b, c); len(others) > 0 {
				d = append(d, "also in "+strings.Join(others, ", "))
			}
			row(b.Name, strings.Join(d, " · "))
		}
		if s.Applied == 0 || s.Applied != s.Generation {
			note("The server has not applied the latest channel access yet.")
		}
		if ms.rolesErr != nil {
			note("Roles could not be read: " + ms.rolesErr.Error())
		}
	case manageMember:
		b := s.box(ms.box)
		title = ms.box + " in " + ms.channel
		if b == nil {
			say(ms.box+" no longer exists.", text)
			break
		}
		state := "stopped"
		if b.Running {
			state = "running"
		} else if !b.Container {
			state = "declared, no container yet"
		}
		if b.Privileged {
			state += " · privileged"
		}
		say("Box "+b.Name+" · "+state, text)
		if r := ms.roles[b.Name]; r != "" {
			say("In "+ms.channel+": "+r, text)
		}
		if b.ChatReason != "" {
			say(b.ChatReason, spaceview.Style{FG: t.Capability})
		}
		if c := s.channel(ms.channel); c != nil {
			if others := m.otherChannels(b, c); len(others) > 0 {
				note("Also in " + strings.Join(others, ", ") + ". Removing it from " + ms.channel + " keeps the box and those channels.")
			}
		}
	case manageAddBox:
		title = "Add a box to " + ms.channel
		for _, b := range m.manageRows() {
			x := s.box(b)
			d := "enrolled"
			if x.Member == "" {
				d = "not in the room yet"
			}
			row(b, d)
		}
		if sel == 0 {
			say("Every box of the space is already in "+ms.channel+".", text)
		}
	case manageAddChannel:
		title = "Add channel"
		field := spaceview.StyleText(" #"+ms.name.text+" ", spaceview.Style{FG: t.Bright, BG: t.Raised, Bold: true})
		rows, items = append(rows, marker(0)+"Name "+field), append(items, 0)
		sel = 1
		say("Who can read it (Space picks):", dim)
		for _, b := range m.manageRows() {
			row(check(b)+b, "")
		}
		m.notInRoomNote(note)
		hint = "type the name · ↓ boxes · Space pick · Tab buttons"
	case manageArchived:
		title = ms.channel + " · archived"
		say("Restore brings back its whole history. Pick who will read it (Space):", text)
		for _, b := range m.manageRows() {
			row(check(b)+b, "")
		}
		m.notInRoomNote(note)
		hint = "Space pick · Tab buttons"
	case manageTemplate:
		title = "Create a box for " + ms.channel
		if ms.form != nil {
			m.templateRows(field, option, say)
		}
		hint = "type in a field · ↓ templates · Enter picks · Tab buttons"
	case manageConfirm:
		r := ms.run
		title = r.title
		for _, l := range r.lines {
			say(l, text)
		}
		if r.started {
			rows, items = append(rows, ""), append(items, -1)
			for _, l := range r.results {
				say(l, text)
			}
			if r.busy {
				say("Running…", dim)
			}
		}
		hint = "Tab moves · Enter runs the focused button"
	}
	return title, rows, items, buttons, hint
}

// detailLines wraps a row's detail, keeping each " · " part on one line
// when it fits there.
func detailLines(wm ansi.Method, detail string, width int, st spaceview.Style) []string {
	var out []string
	line := ""
	for _, part := range strings.Split(detail, " · ") {
		switch {
		case line == "":
			line = part
		case wm.StringWidth(line+" · "+part) <= width:
			line += " · " + part
		default:
			out = append(out, wrapText(wm, line+" ·", width, st)...)
			line = part
		}
	}
	return append(out, wrapText(wm, line, width, st)...)
}

// joinedWord says whether b is in channel now, as this view sees it.
func (m *Model) joinedWord(channel string, b *ManagedBox) string {
	v := m.views[channel]
	if v == nil || b.Account == "" || !v.rosterSeen {
		return "presence not shown here yet"
	}
	for _, mem := range v.members {
		if mem.Account == b.Account {
			return "joined"
		}
	}
	return "not joined"
}

// manageBinding is what a confirmed action is bound to: the room, the
// channel and the box the person saw. A fresh generation is accepted; a
// replaced object is not.
type manageBinding struct{ room, channel, box string }

// moved says what changed since the confirmation, or "".
func (b manageBinding) moved(s *ManageSnapshot, box, channel string) string {
	c, x := s.channel(channel), s.box(box)
	switch {
	case s.Room != b.room:
		return "The room changed since you confirmed."
	case c == nil || c.ID != b.channel:
		return channel + " was replaced since you confirmed."
	case b.box != "" && (x == nil || x.ID != b.box):
		if x == nil {
			return box + " no longer exists."
		}
		return box + " was replaced since you confirmed (now " + x.ID + ")."
	}
	return ""
}

// notInRoomNote names the boxes that cannot be readers yet.
func (m *Model) notInRoomNote(note func(string)) {
	var out []string
	for _, b := range m.overlay.manage.snap.Boxes {
		if b.Member == "" || b.MemberBox != b.ID {
			out = append(out, b.Name)
		}
	}
	if len(out) > 0 {
		note("Not in the room yet: " + strings.Join(out, ", ") + ". Add them to a channel with Add box, which enrolls them first.")
	}
}

// manageVisits numbers Team visits across the dialog's life.
var manageVisits int

// readRoles asks for the Team members' roles in the shown channel, for
// this visit only.
func (m *Model) readRoles() tea.Cmd {
	ms := m.overlay.manage
	manageVisits++
	ms.roles, ms.rolesErr, ms.rolesVisit = nil, nil, manageVisits
	if m.opts.Manage.Roles == nil {
		return nil
	}
	c := ms.snap.channel(ms.channel)
	if c == nil {
		return nil
	}
	var boxes []string
	for _, id := range c.Members {
		if b := ms.snap.memberOf(id); b != nil {
			boxes = append(boxes, b.Name)
		}
	}
	return m.opts.Manage.Roles(RolesRequest{Channel: c.Name, Boxes: boxes, Visit: ms.rolesVisit})
}

// manageRoles takes the roles of the current Team visit.
func (m *Model) manageRoles(msg RolesMsg) {
	o := m.overlay
	if o == nil || o.kind != overlayManage || o.manage.channel != msg.Request.Channel || o.manage.rolesVisit != msg.Request.Visit {
		return
	}
	o.manage.roles, o.manage.rolesErr = msg.Roles, msg.Err
}
