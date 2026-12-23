package chatui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// manageModel is a ready chat view whose Manage hooks record their calls.
type manageHarness struct {
	m        *Model
	reads    int
	steps    []ManageStep
	previews []TemplateRequest
	listed   int
}

func newManageHarness(t *testing.T, width int) *manageHarness {
	t.Helper()
	h := &manageHarness{}
	h.m = New(Options{Space: "trial", Nick: "human", Send: func(Outgoing) tea.Cmd { return nil },
		Manage: ManageOptions{
			Read:      func() tea.Cmd { h.reads++; return nil },
			Run:       func(s ManageStep) tea.Cmd { h.steps = append(h.steps, s); return nil },
			Templates: func() tea.Cmd { h.listed++; return nil },
			Preview:   func(r TemplateRequest) tea.Cmd { h.previews = append(h.previews, r); return nil },
		}})
	h.m.Update(ConnectionMsg{Connected: true})
	h.m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
	return h
}

func (h *manageHarness) key(code rune, mod tea.KeyMod) { press(h.m, code, mod) }

func (h *manageHarness) screen() string { return ansi.Strip(h.m.View().Content) }

// open opens Manage… from the panel's row and answers its read.
func (h *manageHarness) open(t *testing.T, s *ManageSnapshot) {
	t.Helper()
	if panelWidth(h.m.width) == 0 {
		h.m.focusPanel() // narrow: the panel opens over the messages
	}
	if !strings.Contains(h.screen(), "Manage…") {
		t.Fatal("the panel offers no Manage…")
	}
	x, y := hitForID(t, h.m, hitPanelView, panelManage)
	runCmd(click(h.m, x+3, y))
	if h.m.overlay == nil || h.m.overlay.kind != overlayManage || h.reads != 1 {
		t.Fatal("Manage did not open and read")
	}
	h.m.Update(ManageSnapshotMsg{Snapshot: s})
}

// row selects the selectable row whose label starts with label and opens it.
func (h *manageHarness) row(t *testing.T, label string) {
	t.Helper()
	for i, r := range h.m.manageRows() {
		if r == label {
			h.m.overlay.index = i
			if h.m.overlay.manage.page == manageAddChannel {
				h.m.overlay.index = i + 1
			}
			h.key(tea.KeyEnter, 0)
			return
		}
	}
	t.Fatalf("no row %q in %v", label, h.m.manageRows())
}

// button focuses the button labelled label and presses Enter.
func (h *manageHarness) button(t *testing.T, label string) {
	t.Helper()
	for i, b := range h.m.manageButtons() {
		if b == label {
			h.m.overlay.manage.focus = i
			h.key(tea.KeyEnter, 0)
			return
		}
	}
	t.Fatalf("no button %q in %v", label, h.m.manageButtons())
}

func TestManageNotOfferedWithoutHooks(t *testing.T) {
	m, _ := readyModel()
	if strings.Contains(ansi.Strip(m.View().Content), "Manage…") {
		t.Fatal("Manage… offered without hooks")
	}
}

// Adding a new declaration: the confirmation names #space, Cancel has
// focus and runs nothing, a held Enter runs nothing; Add runs enroll, then,
// on the facts read after it, the add with the fresh generation.
func TestManageAddBoxEnrollsThenAdds(t *testing.T) {
	h := newManageHarness(t, 100)
	h.open(t, manageFixture())
	h.row(t, "#research")
	h.button(t, "Add box…")
	h.row(t, "pip")
	if h.m.overlay.manage.page != manageConfirm || h.m.overlay.manage.focus != 0 {
		t.Fatal("no confirmation with Cancel focused")
	}
	if !strings.Contains(h.screen(), "enrolled first, which also gives it #space") {
		t.Fatalf("the #space effect is not shown:\n%s", h.screen())
	}
	h.key(tea.KeyEnter, 0) // Cancel
	if len(h.steps) != 0 || h.m.overlay.manage.page != manageAddBox {
		t.Fatal("Cancel ran or did not go back", h.steps)
	}
	h.row(t, "pip")
	h.m.overlay.manage.focus = 1
	h.m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, IsRepeat: true}))
	if len(h.steps) != 0 {
		t.Fatal("a held Enter ran")
	}
	h.button(t, "Add pip")
	if len(h.steps) != 1 || h.steps[0].Kind != ManageEnroll || h.steps[0].BoxID != "d-pip" || h.steps[0].Generation != 7 {
		t.Fatalf("first step: %+v", h.steps)
	}
	enrolled := manageFixture()
	enrolled.Boxes[2].Member, enrolled.Boxes[2].MemberBox = "m-pip", "d-pip"
	enrolled.Generation, enrolled.Applied = 8, 8
	h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageDone, Snapshot: enrolled})
	if len(h.steps) != 2 || h.steps[1].Kind != ManageAdd || h.steps[1].ChannelID != "c-research" || h.steps[1].Generation != 8 {
		t.Fatalf("second step: %+v", h.steps)
	}
	added := *enrolled
	added.Channels = append([]ManagedChannel(nil), enrolled.Channels...)
	added.Channels[1].Members = append([]string{}, "m-lead", "m-ivy", "m-pip")
	added.Generation, added.Applied = 9, 9
	h.m.Update(ManageResultMsg{Step: h.steps[1], State: ManageDone, Snapshot: &added})
	if len(h.steps) != 2 || !strings.Contains(h.screen(), "pip is in #research.") {
		t.Fatalf("not finished:\n%s", h.screen())
	}
}

// A lost reply runs nothing more and reads the facts; a refusal stops with
// its words.
func TestManageUncertainAndRefused(t *testing.T) {
	h := newManageHarness(t, 100)
	h.open(t, manageFixture())
	h.row(t, "#research")
	h.button(t, "Add box…")
	h.row(t, "pip")
	h.button(t, "Add pip")
	h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageUncertain})
	if len(h.steps) != 1 || h.reads != 2 || h.m.overlay.manage.readPending == "" || !strings.Contains(h.screen(), "outcome unknown") {
		t.Fatalf("uncertain: steps %d reads %d\n%s", len(h.steps), h.reads, h.screen())
	}
	h.button(t, "Close")
	if len(h.steps) != 1 {
		t.Fatal("ran after an unknown outcome")
	}

	h = newManageHarness(t, 100)
	h.open(t, manageFixture())
	h.row(t, "#research")
	h.button(t, "Archive #research…")
	h.button(t, "Archive #research")
	if len(h.steps) != 1 || h.steps[0].Kind != ManageArchive || h.steps[0].ChannelID != "c-research" || h.steps[0].Room != "room-1" {
		t.Fatalf("archive step: %+v", h.steps)
	}
	h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageRefused, Err: errors.New("the channel changed since you looked")})
	if len(h.steps) != 1 || !strings.Contains(h.screen(), "Archive #research: the channel changed since you looked") {
		t.Fatalf("refusal:\n%s", h.screen())
	}
}

// #space offers no Archive; Destroy names every channel and a coordinator
// vacancy; a member page shows the layout remedy with the affected box.
func TestManageWords(t *testing.T) {
	h := newManageHarness(t, 100)
	s := manageFixture()
	s.Boxes[1].RecreatePending = true
	s.Boxes[1].ChatReason = "Box ivy is enrolled but its container lacks the chat folders."
	h.open(t, s)
	h.row(t, "#space")
	for _, b := range h.m.manageButtons() {
		if strings.HasPrefix(b, "Archive") {
			t.Fatal("#space offers Archive")
		}
	}
	h.key(tea.KeyEscape, 0)
	h.row(t, "#research")
	h.row(t, "ivy")
	if !strings.Contains(h.screen(), s.Boxes[1].ChatReason) {
		t.Fatalf("chat layout remedy missing:\n%s", h.screen())
	}
	for _, button := range h.m.manageButtons() {
		if strings.Contains(button, "Recreate") {
			t.Fatalf("Manage offered a credential replacement: %s", button)
		}
	}
	h.key(tea.KeyEscape, 0)
	h.row(t, "lead")
	h.button(t, "Destroy box…")
	got := h.screen()
	for _, want := range []string{"It leaves #space, #research.", "#space, #research will have no coordinator."} {
		if !strings.Contains(got, want) {
			t.Fatalf("destroy words miss %q:\n%s", want, got)
		}
	}
	if len(h.steps) != 0 {
		t.Fatal("a confirmation ran")
	}
}

// Restore starts from the last readers and edits them; a new channel's
// readers are picked; a reserved archived name offers Restore.
func TestManageRestoreAndCreate(t *testing.T) {
	h := newManageHarness(t, 100)
	h.open(t, manageFixture())
	h.row(t, "#parser")
	h.m.overlay.manage.focus = -1
	h.m.overlay.index = 0 // lead (ivy is picked already: the last readers)
	h.key(' ', 0)
	h.button(t, "Restore…")
	h.button(t, "Restore #parser")
	if len(h.steps) != 1 || h.steps[0].Kind != ManageRestore || strings.Join(h.steps[0].Members, ",") != "lead,ivy" || h.steps[0].ChannelID != "c-parser" {
		t.Fatalf("restore: %+v", h.steps)
	}

	h = newManageHarness(t, 100)
	h.open(t, manageFixture())
	h.button(t, "+ Add channel…")
	for _, r := range "docs" {
		h.m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	h.row(t, "ivy")
	h.button(t, "Review…")
	if !strings.Contains(h.screen(), "Who can read it: you and ivy.") {
		t.Fatalf("create words:\n%s", h.screen())
	}
	h.button(t, "Create #docs")
	if len(h.steps) != 1 || h.steps[0].Kind != ManageCreateChannel || h.steps[0].Channel != "#docs" || strings.Join(h.steps[0].Members, ",") != "ivy" {
		t.Fatalf("create: %+v", h.steps)
	}

	h = newManageHarness(t, 100)
	h.open(t, manageFixture())
	h.button(t, "+ Add channel…")
	for _, r := range "parser" {
		h.m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
	h.button(t, "Review…")
	if h.m.overlay.manage.page != manageArchived {
		t.Fatal("a reserved archived name did not offer Restore")
	}
}

// Every page fits narrow windows.
func TestManageFramesFit(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		h := newManageHarness(t, width)
		h.open(t, manageFixture())
		check := func(what string) {
			for _, line := range strings.Split(h.screen(), "\n") {
				if w := ansi.StringWidth(line); w > width {
					t.Fatalf("%d cols, %s: a %d-column line: %q", width, what, w, line)
				}
			}
		}
		check("list")
		h.row(t, "#research")
		check("team")
		h.row(t, "lead")
		h.button(t, "Destroy box…")
		check("destroy")
	}
}

// An unfinished archive, restore or purge is named with its remedy, and no
// lifecycle action is offered until it settles.
func TestManagePendingLifecycle(t *testing.T) {
	h := newManageHarness(t, 100)
	s := manageFixture()
	s.Pending = &ManagedPending{Action: "archive", ChannelID: "c-research", Name: "#research"}
	h.open(t, s)
	if !strings.Contains(h.screen(), "The archive of #research (c-research) is unfinished. Run chat ensure") {
		t.Fatalf("pending not named:\n%s", h.screen())
	}
	if strings.Join(h.m.manageButtons(), ",") != "Close" {
		t.Fatal("list offers", h.m.manageButtons())
	}
	h.row(t, "#research")
	for _, b := range h.m.manageButtons() {
		if strings.HasPrefix(b, "Archive") {
			t.Fatal("Archive offered while a lifecycle change is unfinished")
		}
	}
	h.key(tea.KeyEscape, 0)
	h.row(t, "#parser")
	if strings.Join(h.m.manageButtons(), ",") != "Back" {
		t.Fatal("archived page offers", h.m.manageButtons())
	}
}

func typeManage(m *Model, text string) {
	for _, r := range text {
		m.Update(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
	}
}

// Create from template: the preview is asked for the typed inputs, its
// lines and the #space effect are confirmed, then the box is declared with
// the preview's digest (no container), enrolled and added; Start is not
// run. A box that exists by that name is refused before any preview.
func TestManageCreateFromTemplate(t *testing.T) {
	h := newManageHarness(t, 110)
	h.open(t, manageFixture())
	h.row(t, "#research")
	h.button(t, "Create box from template…")
	if h.listed != 1 {
		t.Fatal("templates not read")
	}
	h.m.Update(TemplatesMsg{Templates: []string{"builtin/project-dev", "user/parser-dev"}})
	h.m.overlay.index = 0
	typeManage(h.m, "ivy")
	h.m.overlay.index = 1
	typeManage(h.m, "mop")
	h.m.overlay.index = 3
	h.key(tea.KeyEnter, 0) // picks user/parser-dev
	h.button(t, "Preview…")
	if len(h.previews) != 0 || !strings.Contains(h.screen(), "A box named ivy already exists") {
		t.Fatalf("an existing name was previewed: %v\n%s", h.previews, h.screen())
	}
	h.m.overlay.manage.focus = -1
	h.m.overlay.index = 0
	h.key(tea.KeyBackspace, 0)
	h.key(tea.KeyBackspace, 0)
	h.key(tea.KeyBackspace, 0)
	typeManage(h.m, "quinn")
	h.button(t, "Preview…")
	if len(h.previews) != 1 || h.previews[0].Box != "quinn" || h.previews[0].Template != "user/parser-dev" || h.previews[0].Account != "mop" ||
		h.previews[0].Channel != "#research" || h.previews[0].Form == 0 {
		t.Fatalf("preview asked for %v", h.previews)
	}
	want := h.previews[0]
	h.m.Update(TemplatePreviewMsg{Request: TemplateRequest{Box: "other"}, Preview: &TemplatePreview{Digest: "x"}})
	if h.m.overlay.manage.page != manageTemplate {
		t.Fatal("a preview of other inputs was taken")
	}
	h.m.Update(TemplatePreviewMsg{Request: want, Preview: &TemplatePreview{Digest: "dg-1", Lines: []PreviewLine{
		{Label: "Workdir", Value: "/workdir/parser (writable)", Origin: "template"},
		{Label: "Capabilities", Value: "net.github", Origin: "feature gh"},
	}}})
	got := h.screen()
	for _, w := range []string{"Workdir: /workdir/parser (writable)  (template)", "Capabilities: net.github  (feature gh)", "gives it #space", "Only its declaration is created"} {
		if !strings.Contains(got, w) {
			t.Fatalf("confirmation misses %q:\n%s", w, got)
		}
	}
	h.button(t, "Create quinn")
	if len(h.steps) != 1 || h.steps[0].Kind != ManageCreateBox || h.steps[0].Preview != "dg-1" || h.steps[0].Template != "user/parser-dev" || h.steps[0].Account != "mop" {
		t.Fatalf("create step: %+v", h.steps)
	}
	declared := manageFixture()
	declared.Boxes = append(declared.Boxes, ManagedBox{Name: "quinn", ID: "d-quinn"})
	h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageDone, Snapshot: declared})
	if len(h.steps) != 2 || h.steps[1].Kind != ManageEnroll || h.steps[1].BoxID != "d-quinn" {
		t.Fatalf("enroll step: %+v", h.steps)
	}
	enrolled := manageFixture()
	enrolled.Boxes = append(enrolled.Boxes, ManagedBox{Name: "quinn", ID: "d-quinn", Member: "m-quinn", MemberBox: "d-quinn"})
	h.m.Update(ManageResultMsg{Step: h.steps[1], State: ManageDone, Snapshot: enrolled})
	if len(h.steps) != 3 || h.steps[2].Kind != ManageAdd {
		t.Fatalf("add step: %+v", h.steps)
	}
	added := manageFixture()
	added.Boxes = enrolled.Boxes
	added.Channels[1].Members = []string{"m-lead", "m-ivy", "m-quinn"}
	h.m.Update(ManageResultMsg{Step: h.steps[2], State: ManageDone, Snapshot: added})
	if len(h.steps) != 3 || !strings.Contains(h.screen(), "Start it from its Box details") {
		t.Fatalf("finish:\n%s", h.screen())
	}
	for _, s := range h.steps {
		if s.Kind == ManageStart {
			t.Fatal("the box was started")
		}
	}
}

// A box replaced by name between steps gets no further step: the run is
// bound to the declaration the person confirmed (opus2's review).
func TestManageAddStopsOnAReplacedBox(t *testing.T) {
	h := newManageHarness(t, 100)
	h.open(t, manageFixture())
	h.row(t, "#research")
	h.button(t, "Add box…")
	h.row(t, "pip")
	h.button(t, "Add pip")
	if len(h.steps) != 1 || h.steps[0].Kind != ManageEnroll {
		t.Fatalf("%+v", h.steps)
	}
	replaced := manageFixture()
	replaced.Boxes[2] = ManagedBox{Name: "pip", ID: "d-pip-2", Member: "m-pip2", MemberBox: "d-pip-2"}
	h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageDone, Snapshot: replaced})
	if len(h.steps) != 1 || !strings.Contains(h.screen(), "pip was replaced since you confirmed (now d-pip-2)") {
		t.Fatalf("ran on a replaced box: %+v\n%s", h.steps, h.screen())
	}
}

// A reply is matched to the action that issued it: one tagged for another
// action changes nothing, and × does not close the dialog while a step runs.
func TestManageReplyBelongsToItsAction(t *testing.T) {
	h := newManageHarness(t, 100)
	h.open(t, manageFixture())
	h.row(t, "#research")
	h.button(t, "Archive #research…")
	h.button(t, "Archive #research")
	step := h.steps[0]
	if step.Run == 0 {
		t.Fatal("the step carries no action token")
	}
	other := step
	other.Run = step.Run + 1000
	h.m.Update(ManageResultMsg{Step: other, State: ManageDone, Snapshot: manageFixture()})
	if !h.m.overlay.manage.run.busy || strings.Contains(h.screen(), "Archive #research: done") {
		t.Fatal("another action's reply finished this one")
	}
	h.m.closeOverlay()
	if h.m.overlay == nil {
		t.Fatal("the dialog closed while its step ran")
	}
	h.m.Update(ManageResultMsg{Step: step, State: ManageDone, Snapshot: manageFixture()})
	if h.m.overlay.manage.run.busy || !strings.Contains(h.screen(), "Archive #research: done") {
		t.Fatalf("its own reply was not taken:\n%s", h.screen())
	}
}

// After the wheel moved the list, the keyboard brings its highlight back
// into view, and a page opened next starts at its own first row.
func TestManageWheelThenKeyboard(t *testing.T) {
	h := newManageHarness(t, 80)
	h.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	s := manageFixture()
	for i := 1; i <= 38; i++ {
		s.Channels = append(s.Channels, ManagedChannel{ID: fmt.Sprint(i), Name: fmt.Sprintf("#team-%02d", i)})
	}
	h.open(t, s)
	x, y := screenCell(t, h.m, "#space")
	for range 20 {
		h.m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	}
	if frame := h.screen(); strings.Contains(frame, "› #space") || !strings.Contains(frame, "#team-20") {
		t.Fatalf("wheel did not move the view alone\n%s", frame)
	}
	h.key(tea.KeyDown, 0)
	if frame := h.screen(); !strings.Contains(frame, "› #research") {
		t.Fatalf("keyboard highlight out of view\n%s", frame)
	}
	for range 20 {
		h.m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	}
	x, y = screenCell(t, h.m, "#team-25")
	runCmd(click(h.m, x+1, y))
	if frame := h.screen(); !strings.Contains(frame, "#team-25 · Team") || h.m.overlay.scroll != 0 {
		t.Fatalf("opened page did not start at its first row (scroll %d)\n%s", h.m.overlay.scroll, frame)
	}
}

// A detail too long for its row wraps under the detail column, each part
// whole where it fits; every line of it opens the same row.
func TestManageDetailWraps(t *testing.T) {
	h := newManageHarness(t, 80)
	h.open(t, manageFixture())
	h.row(t, "#research")
	role := "role builtin/chat-reviewer (box default)"
	h.m.Update(RolesMsg{Request: RolesRequest{Channel: "#research", Visit: h.m.overlay.manage.rolesVisit}, Roles: map[string]string{"ivy": role}})
	frame := h.screen()
	if !strings.Contains(frame, role) || !strings.Contains(frame, "channel operator without the space") {
		t.Fatalf("role not readable\n%s", frame)
	}
	x, y := screenCell(t, h.m, "(box default)")
	runCmd(click(h.m, x, y))
	if h.m.overlay.manage.page != manageMember || h.m.overlay.manage.box != "ivy" {
		t.Fatalf("wrapped line did not open ivy: page %v box %q", h.m.overlay.manage.page, h.m.overlay.manage.box)
	}
	if frame := h.screen(); !strings.Contains(frame, "In #research: "+role) {
		t.Fatalf("Box details lack the role\n%s", frame)
	}
}

// Template names are shown in full, and the form's fields are drawn
// unwrapped, at every width.
func TestManageTemplateNamesInFull(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			h := newManageHarness(t, width)
			h.open(t, manageFixture())
			h.row(t, "#research")
			h.button(t, "Create box from template…")
			names := []string{"user/frontend-reviewer", "user/frontend-developer", "builtin/a-template-whose-name-is-longer-than-a-narrow-dialog"}
			h.m.Update(TemplatesMsg{Templates: names})
			typeManage(h.m, "a-box-name-of-thirty-characters")
			frame := h.screen()
			for _, n := range names[:2] {
				if !strings.Contains(frame, n) {
					t.Fatalf("%s not shown in full\n%s", n, frame)
				}
			}
			if !strings.Contains(strings.Join(strings.Fields(strings.ReplaceAll(frame, "│", "")), " "), names[2]) && !strings.Contains(frame, "builtin/a-template") {
				t.Fatalf("long template lost\n%s", frame)
			}
			if !strings.Contains(frame, "a-box-name-of-thirty-characters") || strings.Contains(frame, "\x1b") {
				t.Fatalf("field drawn wrongly\n%s", frame)
			}
		})
	}
}

func TestManageStartNamesUnattendedAgentAndPrivilege(t *testing.T) {
	h := newManageHarness(t, 100)
	s := manageFixture()
	s.Boxes[1].Running = false
	s.Boxes[1].Privileged = true
	h.open(t, s)
	h.row(t, "#research")
	h.row(t, "ivy")
	h.button(t, "Start ivy…")
	text := strings.Join(strings.Fields(strings.ReplaceAll(h.screen(), "│", " ")), " ")
	for _, want := range []string{
		"A first start builds its image if needed and creates its container.",
		"On an agent box, this also tries to start the agent unattended. It can use the account, consume quota and run session triggers.",
		"Starts a privileged box: it runs with access to root in the space VM, which only you can launch.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("confirmation missing %q in %s", want, text)
		}
	}
	if len(h.steps) != 0 {
		t.Fatalf("confirmation started the box: %+v", h.steps)
	}
	h.button(t, "Start ivy")
	if len(h.steps) != 1 || !h.steps[0].Privileged {
		t.Fatalf("the confirmed step does not say what the dialog named: %+v", h.steps)
	}
}

func TestManageStartReadsCurrentBoxAfterKnownAgentFailure(t *testing.T) {
	h := newManageHarness(t, 100)
	s := manageFixture()
	s.Boxes[1].Running = false
	h.open(t, s)
	h.row(t, "#research")
	h.row(t, "ivy")
	h.button(t, "Start ivy…")
	h.button(t, "Start ivy")
	const detail = "The agent session for box ivy was not launched. No agent credentials."
	h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageUncertain, Err: errors.New(detail)})
	if out := h.screen(); !strings.Contains(out, "Start ivy: "+detail) ||
		!strings.Contains(out, "Waiting for the latest box state before another action can run.") ||
		strings.Contains(out, "reply was lost") || h.reads != 2 {
		t.Fatalf("startup failure missed its diagnostic or fresh read:\n%s", out)
	}
	h.m.Update(ManageSnapshotMsg{Snapshot: s})
	if h.m.overlay.manage.readPending != "" || len(h.steps) != 1 {
		t.Fatal("fresh state did not clear the read guard or repeated Start")
	}
}

// A Start can be refused because the box changed after its dialog was drawn.
// The next dialog then says what the box is now.
func TestManageRefusedStartReadsTheBoxAgain(t *testing.T) {
	h := newManageHarness(t, 100)
	s := manageFixture()
	s.Boxes[1].Running = false
	h.open(t, s)
	h.row(t, "#research")
	h.row(t, "ivy")
	h.button(t, "Start ivy…")
	h.button(t, "Start ivy")
	h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageRefused, Err: errors.New("Nothing was run")})
	if out := h.screen(); !strings.Contains(out, "Start ivy: Nothing was run") || h.reads != 2 || len(h.steps) != 1 {
		t.Fatalf("reads %d, steps %d:\n%s", h.reads, len(h.steps), out)
	}
	now := manageFixture()
	now.Boxes[1].Running, now.Boxes[1].Privileged = false, true
	h.m.Update(ManageSnapshotMsg{Snapshot: now})
	h.button(t, "Close")
	h.button(t, "Start ivy…")
	if out := h.screen(); !strings.Contains(out, "Starts a privileged box") {
		t.Fatalf("the next dialog doesn't name the privileged launch:\n%s", out)
	}
	h.button(t, "Start ivy")
	if len(h.steps) != 2 || !h.steps[1].Privileged {
		t.Fatalf("the confirmed step doesn't say what the dialog named: %+v", h.steps)
	}
}

func TestManageLiveAccessShowsGrantAndPendingIndependentlyOfJoinedSessions(t *testing.T) {
	h := newManageHarness(t, 125)
	s := manageFixture()
	s.LiveAccess = true
	channel := s.channel("#research")
	channel.Access = &ManagedAccess{Mode: "open", Grants: map[string]bool{}, Pending: map[string]bool{}, Joined: map[string]uint64{}}
	var members []string
	for _, b := range s.Boxes {
		if b.Member != "" {
			members = append(members, b.Member)
		}
	}
	if len(members) < 2 {
		t.Fatal("fixture needs a listed and an unlisted reader")
	}
	channel.Members = members[:2]
	channel.Access.Grants[members[0]], channel.Access.Pending[members[0]] = true, true
	channel.Access.Joined[members[0]], channel.Access.Joined[members[1]] = 2, 1
	h.open(t, s)
	h.row(t, "#research")
	view := h.screen()
	if !strings.Contains(view, "Joined · 2 sessions · Granted · true · Invitation pending") ||
		!strings.Contains(view, "Joined · 1 sessions · Granted · false") {
		t.Fatalf("view conflated the committed grant, pending offer and JOIN:\n%s", view)
	}
}

func TestManageTeamTemplateUsesCreatedMemberReceipt(t *testing.T) {
	for _, tc := range []struct {
		name, channel    string
		pending, changed bool
		wantAdd          bool
	}{
		{name: "default invitation", channel: "#space", pending: true},
		{name: "extra invitation", channel: "#research", wantAdd: true},
		{name: "existing pending invitation", channel: "#research", pending: true},
		{name: "changed member", channel: "#research", changed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newManageHarness(t, 110)
			setup := func() *ManageSnapshot {
				s := manageFixture()
				s.LiveAccess = true
				s.Disk = "disk"
				for i := range s.Channels {
					s.Channels[i].AIRCID = "airc-" + s.Channels[i].ID
					s.Channels[i].Access = &ManagedAccess{Grants: map[string]bool{}, Pending: map[string]bool{}, Joined: map[string]uint64{}}
				}
				return s
			}
			h.open(t, setup())
			h.m.overlay.manage.channel = tc.channel
			h.m.confirmCreateBox(TemplateRequest{Box: "quinn", Template: "team-dev", Account: "main"}, &TemplatePreview{Digest: "preview", AutomaticEnrollment: true, ChatEligible: true})
			h.button(t, "Create quinn")
			if len(h.steps) != 1 || h.steps[0].Kind != ManageCreateBox || !h.steps[0].AutomaticEnrollment {
				t.Fatalf("create step %+v", h.steps)
			}
			s := setup()
			s.Generation++
			s.Applied++
			member := "m-quinn"
			if tc.changed {
				member = "m-other"
			}
			s.Boxes = append(s.Boxes, ManagedBox{Name: "quinn", ID: "d-quinn", Member: member, MemberBox: "d-quinn"})
			if tc.pending {
				s.channel(tc.channel).Access.Pending[member] = true
			}
			h.m.Update(ManageResultMsg{Step: h.steps[0], State: ManageDone, CreatedBoxID: "d-quinn", CreatedMemberID: "m-quinn", Snapshot: s})
			if tc.wantAdd {
				if len(h.steps) != 2 || h.steps[1].Kind != ManageAdd || h.steps[1].MemberID != "m-quinn" || h.steps[1].BoxID != "d-quinn" || h.steps[1].Channel != tc.channel {
					t.Fatalf("expected only the reviewed extra invitation: %+v", h.steps)
				}
			} else if len(h.steps) != 1 {
				t.Fatalf("unexpected follow-up: %+v", h.steps)
			}
		})
	}
}
