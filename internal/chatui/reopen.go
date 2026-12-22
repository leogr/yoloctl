package chatui

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// Reopen is explicit and uses the existing stream owner. A fresh model is
// initially connecting, not a failed connection; telemetry loss is separate.
func (m *Model) reopenOffered() bool {
	return m.connectionEnded && !m.connected && !m.reconnecting && !m.deleted && m.opts.Reconnect != nil
}

func (m *Model) reopen() tea.Cmd {
	if !m.reopenOffered() || m.overlay != nil || m.linkPrompt != nil || m.pasting || m.width < 20 || m.height < 7 {
		return nil
	}
	// connection has already marked any in-flight delivery uncertain. Keep
	// that marker and the draft in this model: reconnect never replays it.
	// Once connected again, the person decides whether to send again.
	m.endStopProbe()
	m.reconnecting = true
	m.focus = focusComposer
	m.say(levelWait, "Reopening… Drafts stay in this view. Uncertain sends stay marked.")
	return m.opts.Reconnect()
}

func (m *Model) reopenKey(k tea.KeyPressMsg) (tea.Cmd, bool) {
	if !m.reopenOffered() || m.width < 20 || m.height < 7 || m.suggest != nil {
		return nil, false
	}
	// Committed text may accompany a control-looking code. Only the
	// physical r matching its text is a shortcut in this focused context.
	if k.Text != "" && (k.Code != 'r' || !strings.EqualFold(k.Text, "r")) {
		return nil, false
	}
	key := strings.ToLower(k.Keystroke())
	if key == "shift+tab" && k.Code == tea.KeyTab {
		if m.focus == focusReopen {
			m.focus = focusComposer
		} else {
			m.focus = focusReopen
		}
		return nil, true
	}
	if m.focus != focusReopen {
		return nil, false
	}
	switch {
	case k.Code == tea.KeyEnter && k.Mod == 0,
		k.Code == 'r' && k.Mod == 0 && (k.Text == "" || strings.EqualFold(k.Text, "r")):
		if k.IsRepeat {
			return nil, true
		}
		return m.reopen(), true
	case key == "tab" || key == "esc":
		m.focus = focusComposer
		return nil, true
	}
	return nil, false
}

func (m *Model) reopenFooter(w, y int) string {
	t := m.theme
	label := " Reopen "
	if m.opts.PassiveRestore {
		label = " Reopen chat "
	}
	style := spaceview.DialogButtonStyle(t, m.focus == focusReopen, false)
	hint := " · Shift+Tab focus"
	if m.focus == focusReopen {
		hint = " · r/Enter reopen · Tab/Esc draft"
	}
	m.hits = append(m.hits, hit{x0: 1, x1: 1 + len(label), y: y, area: hitFooter, id: "reopen"})
	runs := []run{deco(" ", spaceview.Style{})}
	runs = append(runs, hoverRuns([]run{deco(label, style)}, m.hovered(hitFooter, 0, "reopen"))...)
	if mark := m.formatHint(); mark != nil {
		runs = append(runs, mark...)
	} else {
		runs = append(runs, deco(hint, spaceview.Style{FG: t.Dim}))
	}

	return paint(m.widthMethod, runs, w, 0, nil, spaceview.Style{})
}

const uncertainSendNotice = "; the last send is uncertain, check history before resending"

type stoppedSpaceMsg struct {
	probe  uint64
	space  vmapi.SpaceStoppedError
	notice string
}

func (m *Model) endStopProbe() {
	m.stopProbe++
	m.stoppedSpace = ""
	if m.noticeOwner == noticeStopped {
		m.clearNotice()
	}
	if m.cancelStopProbe != nil {
		m.cancelStopProbe()
		m.cancelStopProbe = nil
	}
}

func (m *Model) probeStoppedSpace(uncertain bool) tea.Cmd {
	observe := m.opts.ObserveStopped
	if observe == nil || !m.reopenOffered() {
		return nil
	}
	probe, space := m.stopProbe, m.opts.Space
	ctx, cancel := context.WithCancel(m.linkJobs.ctx)
	m.cancelStopProbe = cancel
	return func() tea.Msg {
		defer cancel()
		backoff := time.Second
		for ctx.Err() == nil {
			stopped := observe(ctx)
			if ctx.Err() != nil {
				return nil
			}
			if stopped != "" && string(stopped) == space {
				notice := "Space " + space + " stopped. Draft kept."
				if uncertain {
					notice += " The last send is uncertain. Check history before resending."
				}
				return stoppedSpaceMsg{probe: probe, space: stopped, notice: notice}
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, 15*time.Second)
		}
		return nil
	}
}
