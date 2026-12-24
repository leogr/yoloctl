package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/termgate"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/term"
)

// RunAttached uses the same terminal, input, selection and host integration as
// a tab, with no palette or tab strip. The shared CLI still performs all setup.
// Its inherited session channel prevents recursive frontend startup. A signal
// from signals goes to the client while it sets a session up, and the window
// stays for its answer; later it detaches. ctx ends the window at once.
func RunAttached(ctx context.Context, signals <-chan int, space string, args []string) (detached bool, err error) {
	cfg, err := config.LoadTUI()
	if err != nil {
		return false, err
	}
	m := &model{pending: &atomic.Bool{}, cfg: cfg, standalone: true, attachedSpace: space, initialArgs: args, imageLedger: chatimage.NewLedger()}
	m.imageRegistry = chatimage.NewRegistry(m.imageLedger)
	defer m.resetHostMouse(os.Stdout)
	// runProgram owns context cancellation and graceful terminal cleanup.
	p := termgate.NewProgram(m, nil, nil, m.programOptions()...)
	m.program = p.Program
	m.console = term.NewConsole(24, 80, cfg.ScrollbackLines, m.wake)
	defer func() { _ = m.console.Close() }()
	m.console.SetOSC52Handler(m.handleOSC52Output)
	m.console.SetBellHandler(m.handleBellOutput)
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		for {
			select {
			case sig := <-signals:
				p.Send(attachSignalMsg(sig))
			case <-closed:
				return
			}
		}
	}()
	err = runProgram(ctx, p)
	if p := m.tabs.Focused(); p != nil { // standalone: one tab, one pane
		detached, err = attachedOutcome(ctx, p, err)
		p.Session.Close()
	} else if err == nil {
		if err = m.attachError; err == nil {
			err = ctx.Err()
		}
	}
	return detached, err
}

// attachedOutcome is what the window leaves behind when it closes. Only an
// established session outlives it; an operation that ends before is no detach.
func attachedOutcome(ctx context.Context, p *panes.Pane, err error) (detached bool, _ error) {
	switch {
	case p.Exited:
		return false, attachedCommandResult(p.Session)
	case !p.Session.HolderView():
		return false, errors.Join(err, ctx.Err())
	case ctx.Err() != nil:
		return true, nil
	}
	return true, err
}

func (m *model) chromeRows() int {
	if m.standalone {
		return 0
	}
	return barRows
}

func (m *model) attachedKey(k tea.Key) (tea.Model, tea.Cmd) {
	id := keyIdentity(k)
	if !k.IsRepeat {
		delete(m.consumedKeys, id)
	} else if m.consumedKeys[id] {
		return m, nil
	}
	t := m.tabs.Focused()
	if t == nil {
		return m, nil
	}
	if k.Code >= tea.KeyLeftShift && k.Code <= tea.KeyIsoLevel5Shift {
		if m.toastActionKey(k) {
			return m, nil
		}
		m.sendKey(t.Session, k, false)
		return m, nil
	}
	prefix := isPaletteKey(tea.KeyPressMsg(k), m.cfg.GetPaletteKey())
	if m.attachPrefix != nil {
		previous := *m.attachPrefix
		m.attachPrefix = nil
		// Ctrl+W keeps its old precedence; the tmux-style keys yield to a
		// doubled configured prefix (e.g. palette_key ctrl+d), which forwards it.
		if isStandaloneCloseKey(k) || !prefix && isStandaloneDetachKey(k) {
			if !t.Session.HolderView() {
				// There is no session to leave yet. The client knows whether
				// its operation can go on without it; most would end half done.
				m.consumeToastKey(k)
				t.Session.RequestDetach()
				return m, nil
			}
			return m, tea.Quit
		}
		m.sendKey(t.Session, previous, false)
		m.sendKey(t.Session, previous, true)
		delete(m.keyOwners, keyIdentity(previous))
		if prefix {
			return m, nil
		}
	} else if !prefix && (m.toastEscape(k) || m.toastActionKey(k)) {
		m.consumeToastKey(k)
		return m, nil
	} else if m.cancelPendingPaste(k) {
		return m, nil
	} else if prefix {
		m.attachPrefix = &k
		return m, nil
	}
	if cmd, copied := m.copySelection(k); copied {
		return m, cmd
	}
	if k.Code < tea.KeyLeftShift || k.Code > tea.KeyIsoLevel5Shift {
		m.clearTabSelection()
	}
	m.scrollToLive()
	m.sendKey(t.Session, k, false)
	return m, nil
}

// attachSignalMsg is a signal that the command took for this window.
type attachSignalMsg syscall.Signal

func (m *model) attachSignal(sig syscall.Signal) tea.Cmd {
	p := m.tabs.Focused()
	switch {
	case p == nil: // nothing was started
		m.attachError = context.Canceled
	case !p.Exited && !p.Session.HolderView():
		p.Session.Signal(sig)
		return nil
	}
	return tea.Quit
}

// isStandaloneDetachKey reports whether the key after the palette prefix
// detaches standalone attachment: Ctrl+W, or tmux-style Ctrl+D and plain d.
// Lock modifiers are ignored; any other key is forwarded with the prefix.
func isStandaloneDetachKey(k tea.Key) bool {
	if isStandaloneCloseKey(k) {
		return true
	}
	if s := tea.KeyPressMsg(k).Keystroke(); s == "ctrl+d" || s == "d" {
		return true
	}
	mod := k.Mod &^ (tea.ModCapsLock | tea.ModNumLock)
	switch {
	case mod == 0 && k.Text == "" && k.Code == 0x04:
		return true // legacy C0 Ctrl+D
	case mod == tea.ModCtrl && k.Code == 'd':
		return true
	case mod == 0 && k.Code == 'd':
		return true
	}
	return false
}

// isStandaloneCloseKey is the original Ctrl+W detach check, unchanged.
func isStandaloneCloseKey(k tea.Key) bool {
	return tea.KeyPressMsg(k).Keystroke() == "ctrl+w" || k.Code == 0x17 && k.Mod == 0
}

// A setup failure has no holder snapshot: its diagnostic was drawn only in
// the temporary standalone screen, which is gone when RunAttached returns.
// Keep that screen's bounded plain-text tail alongside the original status.
// It is display output only, never session protocol or operation evidence.
func attachedCommandResult(s *term.Session) error {
	err := s.Wait(time.Second)
	if err == nil || s.HolderView() {
		return err
	}
	tail := attachedSetupOutput(s.GridText())
	if tail == "" {
		return err
	}
	return fmt.Errorf("%w; last setup output:\n%s", err, tail)
}

const attachedSetupOutputLimit = 4 << 10

func attachedSetupOutput(grid string) string {
	var lines []string
	for _, line := range strings.Split(grid, "\n") {
		line = strings.TrimRight(line, " \t")
		// Session.Wait has already appended the frontend's own exit banner.
		if strings.HasPrefix(line, "✗ exit ") || strings.HasPrefix(line, "✓ exit ") ||
			line == term.ExitCloseHint || strings.HasPrefix(line, term.ExitCloseHint+" ·") {
			continue
		}
		lines = append(lines, line)
	}
	text := strings.TrimSpace(strings.Join(lines, "\n"))
	if len(text) > attachedSetupOutputLimit {
		text = strings.ToValidUTF8(text[len(text)-attachedSetupOutputLimit:], "")
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
}
