package tui

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
)

// A live command typed in the palette brings forward the running view that
// already shows it; only prefix c opens a second copy. leogr's answers to
// DESIGN-r2.2 (Q1 a, Q2 a, Q3 keep: slice A's view key; Q4 b: no folder
// check) are one switch each. Variables only so tests can run the other
// answer; they are not settings.
var (
	// Q1: true reuses every live command; false only views that show the
	// same thing each time (attach, follow, chat, space view, a followed
	// log), so a shell, an SSH session or an editor opens anew.
	reuseEveryLiveCommand = false
	// Q2: an empty pane in the current tab takes the command, as before.
	emptyPaneFirst = true
)

// reusableView reports whether a typed live command may bring forward an
// open view (Q1).
func reusableView(args []string) bool {
	if reuseEveryLiveCommand {
		return true
	}
	if _, ok := attachViewKey(args); ok || followedLog(args) {
		return true
	}
	v, ok := parseReopenView(args)
	if !ok {
		return false
	}
	switch v.kind {
	case "follow", "chat", "view", "activity":
		return true
	}
	return false
}

// followedLog reports `box logs -f` or `space logs -f` with any other
// options: its view key is the identical command line, so `--unit`, a log
// level or a bare `--host` (every space) stay their own views.
func followedLog(args []string) bool {
	return len(args) >= 2 && (args[0] == "box" || args[0] == "space" || args[0] == "sp") && args[1] == "logs" && hasFollow(args[2:])
}

// pinLaunchArgs writes the implicit space into argv as a launch does: a pane
// keeps its argv pinned, so a typed line is compared in the same form.
func (m *model) pinLaunchArgs(args []string) []string {
	if m.standalone {
		return slices.Clone(args)
	}
	return pinReopenArgs(args, func() (string, error) { return m.reopenSpace(spaceenv.Current()) })
}

// typedMatch is a running pane a typed line would show: by what it shows
// now, or (opened) only by the argv it was started with, which a follow
// replaces with its resolved form once it registers.
type typedMatch struct {
	tab  *tabs.Tab
	pane *panes.Pane
}

// typedMatchOf finds the running pane a pinned line would show: the focused
// pane of the current tab first, then in findView's order.
func (m *model) typedMatchOf(pinned []string) (typedMatch, bool) {
	key := openerViewKey(pinned)
	try := func(t *tabs.Tab, p *panes.Pane) (typedMatch, bool) {
		switch {
		case p == nil || p.Session == nil || !live(p):
		case paneViewKey(p).shows(key):
			return typedMatch{tab: t, pane: p}, true
		case p.Opened != nil && openerViewKey(p.Opened).shows(key):
			return typedMatch{tab: t, pane: p}, true
		}
		return typedMatch{}, false
	}
	order := slices.Clone(m.tabs.Tabs)
	if cur := m.tabs.Current(); cur != nil {
		if c, ok := try(cur, cur.Focused()); ok {
			return c, true
		}
		order = append([]*tabs.Tab{cur}, slices.DeleteFunc(order, func(t *tabs.Tab) bool { return t == cur })...)
	}
	for _, t := range order {
		for _, p := range t.Layout.Panes() {
			if c, ok := try(t, p); ok {
				return c, true
			}
		}
	}
	return typedMatch{}, false
}

// ResolveRelativeFollow uses the host's shared file resolver off the UI loop.
var ResolveRelativeFollow func(context.Context, string, string) filelink.SearchResult

type relativeFollowResult struct {
	args       []string
	generation uint64
	submission uint64
	result     filelink.SearchResult
}

func (m *model) finishRelativeFollow(msg relativeFollowResult) tea.Cmd {
	if msg.generation != m.spaceGeneration || msg.submission != m.paletteSubmission {
		return nil
	}
	if len(msg.result.Matches) != 1 {
		m.openLive(msg.args)
		return nil
	}
	target := msg.result.Matches[0]
	args := followTargetArgs(target)
	v, _ := parseReopenView(msg.args)
	if v.format != "" && v.format != "auto" {
		args = append(args[:len(args)-2], append([]string{"--format", v.format}, args[len(args)-2:]...)...)
	}
	if tab, pane := m.findView(openerViewKey(args), func(p *panes.Pane) bool { return p.Session != nil && live(p) }); pane != nil {
		return m.bringForward(tab, pane, "follow "+target.Path)
	}
	m.openLive(args)
	return nil
}

// reuseTyped brings forward the view a typed live command would open. It
// reports whether it took the command, and the command that fades its
// status.
func (m *model) reuseTyped(args []string) (bool, tea.Cmd) {
	if !reusableView(args) {
		return false, nil
	}
	pinned := m.pinLaunchArgs(args)
	if relativeVMFollow(pinned) {
		if ResolveRelativeFollow == nil {
			return false, nil
		}
		v, _ := parseReopenView(pinned)
		generation, submission := m.spaceGeneration, m.paletteSubmission
		return true, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), hostFailSafe)
			defer cancel()
			return relativeFollowResult{args: pinned, generation: generation, submission: submission, result: ResolveRelativeFollow(ctx, v.space, v.path)}
		}
	}
	first, ok := m.typedMatchOf(pinned)
	if !ok {
		return false, nil
	}

	return true, m.bringForward(first.tab, first.pane, "")
}

// relativeVMFollow reports a VM Follow operand needing a fresh space search.
func relativeVMFollow(pinned []string) bool {
	v, ok := parseReopenView(pinned)
	return ok && v.kind == "follow" && !v.host && v.root == "" && v.navigationRoot == "" && v.path != "" && !filepath.IsAbs(v.path) && v.path != "~" && !strings.HasPrefix(v.path, "~/")
}

// bringForward shows p, ending a sibling's zoom that hides it. It says so
// only when it moved the person (another tab or pane, or a zoom ended), or
// with the full path of a resolved relative follow; a view already in front
// gets no message.
func (m *model) bringForward(t *tabs.Tab, p *panes.Pane, fullPath string) tea.Cmd {
	z := t.Layout.Zoomed()
	inFront := t == m.tabs.Current() && t.Focused() == p // a pane behind a zoom is never focused
	if z != nil && z != p {
		t.Layout.ToggleZoom()
		m.layoutTab(t)
	}
	m.activatePane(t, p)
	again := m.panePrefix().String() + " c opens it again in a new tab"
	switch {
	case fullPath != "":
		return m.reuseStatus(fullPath + " was already open · " + again)
	case !inFront:
		return m.reuseStatus("already open · " + again)
	}
	return nil
}

// reuseStatus is the one place a reuse says what happened (leogr: the header
// line "for now"; its placement is to be reviewed). It shows text in place
// of the header's key hint until it fades after noticeTime.
func (m *model) reuseStatus(text string) tea.Cmd {
	m.headerStatus = text
	m.headerStatusEpoch++
	epoch := m.headerStatusEpoch
	return tea.Tick(noticeTime, func(time.Time) tea.Msg { return headerStatusExpireMsg(epoch) })
}

// headerStatusExpireMsg ends the header status it was scheduled for; a newer
// status has its own.
type headerStatusExpireMsg uint64

func (m *model) headerStatusExpired(msg headerStatusExpireMsg) {
	if uint64(msg) == m.headerStatusEpoch {
		m.headerStatus = ""
	}
}
