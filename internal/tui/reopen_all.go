package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

type reopenAllTarget struct {
	space, disk string
	generation  uint64
}

type reopenAllCheck struct {
	target reopenAllTarget
	cancel context.CancelFunc
}

type reopenAllStatus struct {
	check   *reopenAllCheck
	stopped vmapi.SpaceStoppedError
}

type reopenAllStart struct {
	target reopenAllTarget
	run    uint64
}

// requestReopenAll checks the host before opening any saved pane. An optional
// status read may confirm a stop. Other results keep the ordinary view path.
func (m *model) requestReopenAll() tea.Cmd {
	if m.reopenCheck != nil || m.reopenStart != nil {
		return nil
	}
	if m.readStoppedSpace == nil || m.layoutDisk == "" {
		m.reopenAll(false)
		return nil
	}
	ctx, cancel := context.WithCancel(m.reopenContext)
	check := &reopenAllCheck{target: reopenAllTarget{m.ctxSpace, m.layoutDisk, m.spaceGeneration}, cancel: cancel}
	m.reopenCheck = check
	read := m.readStoppedSpace
	return func() tea.Msg {
		defer cancel()
		stopped := read(ctx, check.target.space, check.target.disk)
		if ctx.Err() != nil {
			return nil
		}
		return reopenAllStatus{check, stopped}
	}
}

func (m *model) reopenAllCell(x int) bool {
	label := m.reopenAllLabel()
	return label != "" && x >= m.width-ansi.StringWidth(label)
}

func (m *model) cancelReopenCheck() {
	if m.reopenCheck != nil {
		m.reopenCheck.cancel()
		m.reopenCheck = nil
	}
}

func (m *model) receiveReopenAll(status reopenAllStatus) {
	if m.reopenCheck != status.check {
		return
	}
	m.cancelReopenCheck()
	target := status.check.target
	if !m.reopenAllCurrent(target) || !m.reopenAllShown() || m.toastSuppressed() || m.noticeFocused {
		return
	}
	if !m.reopenAllDiskMatches(target) {
		m.postNotice(prettylog.KindWarn, "The saved layout's space changed. Reopen this TUI and try again.")
		return
	}
	if status.stopped == vmapi.SpaceStoppedError(target.space) {
		m.openConfirm(&closeConfirm{reopen: &target})
		return
	}
	m.reopenAll(false)
}

func (m *model) reopenAllCurrent(t reopenAllTarget) bool {
	return m.ctxSpace == t.space && m.spaceGeneration == t.generation && m.layoutDisk == t.disk
}

func (m *model) reopenAllDiskMatches(t reopenAllTarget) bool {
	if !m.reopenAllCurrent(t) {
		return false
	}
	disk, err := spaceDiskID(t.space)
	return err == nil && disk == t.disk
}

func (m *model) startSpaceAndReopen(t reopenAllTarget) tea.Cmd {
	m.cancelConfirm()
	if !m.reopenAllShown() || !m.reopenAllDiskMatches(t) {
		m.postNotice(prettylog.KindWarn, "The saved layout's space changed. Reopen this TUI and try again.")
		return nil
	}
	if m.console.Busy() {
		m.postNotice(prettylog.KindWarn, "Wait for the palette command to finish or interrupt it first.")
		return nil
	}
	m.enterPalette()
	m.clearSuggestions()
	cmd, started := m.runConsoleCommand([]string{"space", "start", t.space})
	if started {
		m.reopenStart = &reopenAllStart{t, m.consoleRuns}
	}
	return cmd
}

// syncReopenStart follows only the console run launched by the confirmation.
func (m *model) syncReopenStart() {
	start := m.reopenStart
	if start == nil || m.console.Busy() {
		return
	}
	m.reopenStart = nil
	if m.consoleRuns != start.run || !m.reopenAllCurrent(start.target) || !m.reopenAllShown() {
		return
	}
	if m.console.LastExit() != 0 {
		m.postNotice(prettylog.KindWarn, "Space start failed. Saved panes are still closed.")
		return
	}
	if !m.reopenAllDiskMatches(start.target) {
		m.postNotice(prettylog.KindWarn, "The saved layout's space changed. Reopen this TUI and try again.")
		return
	}
	m.reopenAll(false)
}
