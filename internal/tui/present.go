package tui

import (
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/term"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// PresentRun is how a host TUI decides a ```yoloctl chip's ▶ Run: it parses
// line again with the fence parser's refusals and checks it against the
// fixed one-click list for space, then returns the argv to run and the value
// that binds the run to the disk and box the chip showed. cmd/yoloctl sets
// it; without it no chip runs.
var PresentRun func(line, space, disk, boxID string) (argv []string, env string, err error)

// presentNotice is shown in the source tab when a Run cannot start here.
func (m *model) refusePresent(home *panes.Pane, why string) {
	t, _ := m.tabs.Owner(func(p *panes.Pane) bool { return p == home })
	m.postTabNotice(t, prettylog.KindWarn, "This command can't run from a chip here ("+why+"); copy it to run it yourself.")
}

// handlePresentRequest is one ▶ Run activation from a native chat or Follow
// view. Every check is the TUI's own: the view only asks. The run opens in
// a new tab that a saved layout never keeps or reopens.
func (m *model) handlePresentRequest(r termio.TabRequest, from *term.Session) {
	if from == nil {
		return
	}
	_, p := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == from })
	if p == nil || p.Exited {
		return // a closed or replaced view: its queued request opens nothing
	}
	select {
	case <-from.Done():
		return
	default:
	}
	if v, ok := parseReopenView(p.Args); !isChatView(p.Args) && (!ok || v.kind != viewFollow) {
		return // only chat and Follow draw fences
	}
	var err error
	if err = r.ValidatePresent(); err != nil {
		m.refusePresent(p, "an invalid request")
		return
	}
	if m.standalone || m.spaceBound || PresentRun == nil {
		m.refusePresent(p, "chips run only in a host TUI")
		return
	}
	// One run per activation of that view session; a repeat opens nothing.
	if r.PresentGesture <= m.presentGestures[from] {
		return
	}
	if m.presentGestures == nil {
		m.presentGestures = map[*term.Session]uint64{}
	}
	m.presentGestures[from] = r.PresentGesture
	space := m.presentSourceSpace(p)
	if space == "" {
		m.refusePresent(p, "its pane names no space")
		return
	}
	// The disk the source is on: the one this window entered for its own
	// space, the space's host record for a pane of another space.
	disk := m.layoutDisk
	if space != m.ctxSpace {
		if disk, err = spaceDiskID(space); err != nil {
			disk = ""
		}
	}
	if disk == "" || r.PresentDisk != disk {
		m.refusePresent(p, "space "+space+" is not on the disk the chip showed")
		return
	}
	argv, env, err := PresentRun(r.PresentLine, space, r.PresentDisk, r.PresentBoxID)
	if err != nil {
		m.refusePresent(p, err.Error())
		return
	}
	pane := m.startPaneWith(argv, m.viewRows(), max(m.width, 20), []string{env}, true)
	if pane == nil {
		return
	}
	m.addTab(pane)
}

// presentSourceSpace is the space a chat or Follow pane shows: the space
// its own command names, or for a host file the window's.
func (m *model) presentSourceSpace(p *panes.Pane) string {
	v, ok := parseReopenView(p.Args)
	if !ok {
		return ""
	}
	if v.host || !v.spaceExplicit {
		return m.ctxSpace
	}
	return v.space
}
