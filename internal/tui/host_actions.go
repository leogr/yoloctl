package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/hostintegration"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
	"github.com/leogr/yoloctl/internal/tui/term"
)

var readHostImage = hostintegration.ReadImage
var openHostURL = hostintegration.OpenURL

// hostFailSafe bounds one wait of a request that only an open view makes (an
// image upload's reply, a chat image fetch, the mouse encoding answer), where
// no Ctrl+C reaches that one request. A var for tests.
var hostFailSafe = 2 * time.Minute

func (m *model) browserHandler() func(*term.Session, session.BrowserRequest, <-chan struct{}) {
	if m.cfg.BrowserPolicy() == "off" {
		return nil
	}
	return m.receiveBrowserRequest
}

type browserPrompt struct {
	surface *term.Session
	request session.BrowserRequest
	done    <-chan struct{}
	// A page that asks for a browser reply: callback when its one reply can be received,
	// unreceivable (why not) when it cannot. The window decides this from
	// the page itself, never from the box.
	callback     *hostintegration.CallbackIntent
	unreceivable string
}

type browserDialog struct {
	surface       *term.Session
	returnPalette bool
	// receiveShown is whether the frame on screen offered Ctrl+O for a
	// browser reply: only a frame that shows the whole prompt does.
	receiveShown bool
	// present is a chip's ⚠ Confirm (present.go) held in the same slot, so
	// every place that keeps input from the panes under a prompt does so
	// for it too. surface is then the view session that asked, and the pane
	// overlay draws it beside the chip.
	present  *presentConfirm
	download *downloadPrompt
}

type browserRequestMsg browserPrompt
type browserFinishedMsg struct {
	surface *term.Session
	id      string
	err     error
}

func (m *model) receiveBrowserRequest(s *term.Session, request session.BrowserRequest, done <-chan struct{}) {
	m.program.Send(browserRequestMsg{surface: s, request: request, done: done})
}

func (m *model) browserRequest(msg browserRequestMsg) tea.Cmd {
	if m.browserPrompts == nil {
		m.browserPrompts = make(map[*term.Session]browserPrompt)
	}
	tab, pane := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == msg.surface && !p.Exited })
	if tab != nil {
		// The prompt still opens at once, as for a background tab: a tab
		// other than the current one is badged as before, and a pane other
		// than the focused one is marked.
		if tab != m.tabs.Current() {
			tab.Badge = true
		}
		if pane != tab.Focused() || tab != m.tabs.Current() {
			pane.Mark = true
		}
	}
	if tab == nil {
		return func() tea.Msg {
			_ = msg.surface.Host().ReplyBrowser(msg.request.ID, errors.New("requesting tab is no longer attached"))
			return nil
		}
	}
	prompt := browserPrompt(msg)
	switch intent, err := hostintegration.ParseCallbackIntent(msg.request.URL, msg.request.CallbackPort); {
	case err == nil:
		prompt.callback = &intent
	case !errors.Is(err, hostintegration.ErrNoCallback):
		prompt.unreceivable = err.Error()
	}
	m.browserPrompts[msg.surface] = prompt
	// A page that asks for a browser reply always asks, even with "on".
	if m.cfg.BrowserPolicy() == "on" && prompt.callback == nil && prompt.unreceivable == "" {
		return m.answerBrowser(prompt, true)
	}
	m.showBrowserDialog()
	return func() tea.Msg {
		<-msg.done
		return browserFinishedMsg{surface: msg.surface, id: msg.request.ID}
	}
}

func (m *model) currentBrowserPrompt() *browserPrompt {
	if m.browserDialog == nil {
		return nil
	}
	request, ok := m.browserPrompts[m.browserDialog.surface]
	if !ok {
		return nil
	}
	select {
	case <-request.done:
		return nil
	default:
		return &request
	}
}

// Ask prompts appear immediately, including for a background tab or while a
// palette command is running. Keep the current tab and palette draft intact;
// queued prompts are presented one at a time, in tab order.
func (m *model) showBrowserDialog() {
	if m.browserDialog != nil {
		return
	}
	_, p := m.tabs.Owner(func(p *panes.Pane) bool {
		prompt, ok := m.browserPrompts[p.Session]
		if !ok || p.Exited {
			return false
		}
		select {
		case <-prompt.done:
			return false
		default:
			return true
		}
	})
	if p != nil {
		m.cancelConfirm() // a browser prompt cancels an open close popup (Keep)
		m.closeSpacePicker()
		m.closePicker()  // and an open tab picker
		m.disarmPrefix() // a prefix never acts on the key after the prompt
		m.browserDialog = &browserDialog{surface: p.Session, returnPalette: m.focusPalette}
		m.focusPalette = true
	}
}

func (m *model) finishBrowserPrompt(surface *term.Session, id string) {
	if pending, ok := m.browserPrompts[surface]; !ok || pending.request.ID != id {
		return
	}
	delete(m.browserPrompts, surface)
	if dialog := m.browserDialog; dialog != nil && dialog.surface == surface {
		m.focusPalette = dialog.returnPalette
		m.browserDialog = nil
		m.showBrowserDialog()
	}
}

func (m *model) answerBrowser(prompt browserPrompt, accept bool) tea.Cmd {
	return m.answerBrowserChoice(prompt, accept, false)
}

// answerBrowserChoice opens the page when accepted; receive is the person's
// choice to receive one browser reply for a request that offers it.
func (m *model) answerBrowserChoice(prompt browserPrompt, accept, receive bool) tea.Cmd {
	m.finishBrowserPrompt(prompt.surface, prompt.request.ID)
	return func() tea.Msg {
		var err error
		if !accept {
			err = errors.New("browser request declined on host")
		} else {
			// OpenURL bounds the opener itself; the holder withdrawing the
			// request (prompt.done) cancels it.
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			select {
			case <-prompt.done:
				return browserFinishedMsg{surface: prompt.surface, id: prompt.request.ID, err: errors.New("browser request expired")}
			default:
			}
			go func() {
				select {
				case <-prompt.done:
					cancel()
				case <-ctx.Done():
				}
			}()
			err = openHostURL(ctx, prompt.request.URL)
		}
		replyErr := prompt.surface.Host().ReplyBrowserCallback(prompt.request.ID, err, receive)
		if err == nil {
			err = replyErr
		}
		return browserFinishedMsg{surface: prompt.surface, id: prompt.request.ID, err: err}
	}
}

func (m *model) browserKey(k tea.Key) (tea.Cmd, bool) {
	if m.browserDialog == nil {
		return nil, false
	}
	if m.browserDialog.present != nil {
		return m.presentKey(k), true
	}
	if m.browserDialog.download != nil {
		return m.downloadKey(k), true
	}
	prompt := m.currentBrowserPrompt()
	if prompt == nil || k.IsRepeat {
		return nil, true
	}
	asksReply := prompt.callback != nil || prompt.unreceivable != ""
	if k.Code == 'o' && k.Mod & ^(tea.ModCapsLock|tea.ModNumLock) == tea.ModCtrl {
		switch {
		case prompt.callback != nil:
			if m.browserDialog == nil || !m.browserDialog.receiveShown {
				return nil, true // the frame on screen did not offer it
			}
			return m.verifyBrowserReply(*prompt), true
		case prompt.unreceivable != "":
			return nil, true // only Open only or Cancel
		}
		return m.answerBrowserChoice(*prompt, true, false), true
	}
	if asksReply && k.Code == 'n' && k.Mod & ^(tea.ModCapsLock|tea.ModNumLock) == tea.ModCtrl {
		return m.answerBrowserChoice(*prompt, true, false), true
	}
	if k.Code == tea.KeyEscape && k.Mod & ^(tea.ModCapsLock|tea.ModNumLock) == 0 {
		return m.answerBrowser(*prompt, false), true
	}
	// Ordinary typing, paste and Enter are not approval and must not reach the
	// obscured editor or child. Ctrl+O is deliberately an explicit choice.
	return nil, true
}

func (m *model) browserPopup(rows int) []string {
	if d := m.browserDialog; d != nil && d.download != nil {
		return m.downloadPopup(rows)
	}
	prompt := m.currentBrowserPrompt()
	if prompt == nil || rows <= 0 {
		return nil
	}
	var lines []string
	if _, p := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == prompt.surface }); p != nil {
		label := strings.Join(strings.Fields(ansi.Strip(p.Title())), " ")
		lines = append(lines, ansi.Truncate("From: "+label, max(m.width-4, 1), "…"))
	}
	switch {
	case prompt.callback != nil:
		c := prompt.callback
		receive := popup{Title: "Receive the browser's reply?"}
		inner, _, _ := receive.layout(m.width, rows)
		wrap := func(s string) []string { return strings.Split(ansi.Wrap(s, max(inner, 1), ""), "\n") }
		receive.Footer = strings.Join(wrap("Ctrl+O Open and receive one reply · Ctrl+N Open only"), "\n")
		_, _, capacity := receive.layout(m.width, rows)
		// The warnings come right under the site. Ctrl+O is offered only in
		// a frame that shows every line of the prompt whole.
		head := append(lines, wrap("Site: "+chatimage.NeutralizeText(siteOrigin(prompt.request.URL)))...)
		if c.Host == "localhost" {
			head = append(head, wrap("This window listens on IPv4 only. If your browser uses IPv6 (::1), the reply could go to another service on this computer.")...)
		}
		if !c.HasState {
			head = append(head, wrap("yoloctl can't tell which page sent the reply. Another program on this computer, or a browser finishing an earlier visit, can send the first matching request. Its contents will go to this box.")...)
		}
		lines = append(head, wrap(fmt.Sprintf("The browser's reply goes back to the program in this box that opened this page, on port %d.", c.Port))...)
		lines = append(lines, wrap("Redirects on that port stay in the box; others open in your browser.")...)
		whole := len(lines) <= capacity
		if m.browserDialog != nil {
			m.browserDialog.receiveShown = whole
		}
		if !whole {
			receive.Footer = strings.Join(wrap("Ctrl+N Open only · Enlarge the window to receive the reply"), "\n")
		}
		receive.Lines = lines
		return m.renderPopup(receive, m.width, rows)
	case prompt.unreceivable != "":
		cannot := popup{Title: "The browser's reply cannot be received"}
		inner, _, _ := cannot.layout(m.width, rows)
		wrap := func(s string) []string { return strings.Split(ansi.Wrap(s, max(inner, 1), ""), "\n") }
		cannot.Footer = strings.Join(wrap("Ctrl+N Open without receiving a reply"), "\n")
		lines = append(lines, wrap("Site: "+chatimage.NeutralizeText(siteOrigin(prompt.request.URL)))...)
		cannot.Lines = append(lines, wrap(chatimage.NeutralizeText(prompt.unreceivable)+", so its reply would land on this computer.")...)
		return m.renderPopup(cannot, m.width, rows)
	}
	lines = append(lines, chatimage.NeutralizeText(prompt.request.URL))
	return m.renderPopup(popup{
		Title: "Open link in your browser?", Lines: lines,
		Footer: "Ctrl+O Open",
	}, m.width, rows)
}

// browserCloseHit uses the same placement as View: row zero in the
// palette and a bottom-aligned frame in standalone mode.
func (m *model) browserCloseHit(mouse tea.Mouse) bool {
	if o := m.presentOverlay(); o != nil {
		x, y := m.overlayPoint(o, mouse)
		return mouse.Button == tea.MouseLeft && o.h >= 3 && y == 0 && x >= 0 && x == spaceview.DialogCloseColumn(o.w)
	}
	if mouse.Button != tea.MouseLeft || mouse.X < 0 || mouse.X != spaceview.DialogCloseColumn(m.width) {
		return false
	}
	rows, top := m.modalRows()
	return len(rows) >= 3 && mouse.Y == top
}

// modalRows is the open prompt as painted, and its first screen row.
func (m *model) modalRows() ([]string, int) {
	if m.standalone {
		height := m.viewRows()
		rows := m.browserPopup(height)
		return rows, height - len(rows)
	}
	return m.browserPopup(1 + m.overlayMaxContentRows()), 0
}

// imagePasteKey is a temporary input owner for one Ctrl+V press/release pair.
// started and consumed are used only by the session's ordered input worker. An
// image consumes both events; a non-image clipboard preserves both encoded
// events. Keys typed while it waits queue behind it: Ctrl+C on its pane stops
// it (cancelPendingPaste).
type imagePasteKey struct {
	*term.Session
	started  bool
	consumed bool
	read     func(context.Context) (hostintegration.ClipboardImage, error)
	// Retirement belongs either to the first interrupt or to the input
	// worker when it commits the paste result. A retired paste cannot consume
	// another Ctrl+C, even while its input worker is unwinding.
	queued  atomic.Int32
	retired atomic.Bool
	stop    chan struct{}
}

func newImagePasteKey(s *term.Session) *imagePasteKey {
	return &imagePasteKey{Session: s, read: readHostImage, stop: make(chan struct{})}
}

func (k *imagePasteKey) pending() bool { return k.queued.Load() > 0 && !k.retired.Load() }

func (k *imagePasteKey) cancel() bool {
	if !k.retired.CompareAndSwap(false, true) {
		return false
	}
	close(k.stop)
	return true
}

func (k *imagePasteKey) SendInput(fallback []byte) error {
	fallback = bytes.Clone(fallback)
	k.queued.Add(1)
	err := k.PrepareInput(func(ctx context.Context) ([]byte, error) {
		defer k.queued.Add(-1)
		if k.started {
			if k.consumed {
				return nil, nil
			}
			return fallback, nil
		}
		k.started = true
		if k.retired.Load() {
			return k.finish(nil, nil)
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			select {
			case <-k.stop:
				cancel()
			case <-ctx.Done():
			}
		}()
		data, err := k.read(ctx)
		if k.retired.Load() {
			return k.finish(nil, nil)
		}
		if errors.Is(err, hostintegration.ErrNoImage) {
			return k.finish(fallback, nil)
		}
		k.consumed = true
		if err != nil {
			return k.finish(nil, err)
		}
		upload, cancelUpload := context.WithTimeout(ctx, hostFailSafe)
		defer cancelUpload()
		path, err := k.Host().PasteImage(upload, data)
		if err != nil {
			return k.finish(nil, err)
		}
		return k.finish(pasteBytes(hostintegration.ImagePathText(path), k.BracketedPaste()), nil)
	})
	if err != nil {
		k.queued.Add(-1) // never queued: it never runs
	}
	return err
}

func (k *imagePasteKey) finish(data []byte, err error) ([]byte, error) {
	if !k.retired.CompareAndSwap(false, true) {
		k.consumed = true // suppress the remaining packets of the canceled Ctrl+V
		return nil, errors.New("image paste: canceled")
	}
	if err != nil {
		return nil, fmt.Errorf("image paste: %w", err)
	}
	return data, nil
}

// cancelPendingPaste lets Ctrl+C on the focused pane stop the image pastes
// still waiting in its input. The key is used up, like the Ctrl+V that started
// the paste; the next Ctrl+C reaches the program.
func (m *model) cancelPendingPaste(k tea.Key) bool {
	id := keyIdentity(k)
	mod := k.Mod & ^(tea.ModCapsLock | tea.ModNumLock)
	if m.keyOwners[id] != nil || k.IsRepeat || (k.Code != 'c' || mod != tea.ModCtrl) && (k.Code != 0x03 || mod != 0) {
		return false
	}
	p := m.tabs.Focused()
	if m.focusPalette || p == nil || p.Exited || p.Session == nil {
		return false
	}
	pending := m.pendingPastes(p.Session)
	canceled := false
	for _, paste := range pending {
		canceled = paste.cancel() || canceled
	}
	if canceled {
		if m.consumedKeys == nil {
			m.consumedKeys = make(map[rune]bool)
		}
		m.consumedKeys[id] = true
	}
	return canceled
}

// pendingPastes returns a pane's pastes that still wait, forgetting the others.
func (m *model) pendingPastes(s *term.Session) []*imagePasteKey {
	kept := m.pastes[s][:0]
	for _, paste := range m.pastes[s] {
		if paste.pending() {
			kept = append(kept, paste)
		}
	}
	if len(kept) == 0 {
		delete(m.pastes, s)
		return nil
	}
	m.pastes[s] = kept
	return kept
}

func (m *model) imageKey(target keyTerminal, k tea.Key, release bool) keyTerminal {
	if release || !m.cfg.ClipboardEnabled() {
		return target
	}
	if k.IsRepeat {
		if owner, ok := m.keyOwners[keyIdentity(k)].(*imagePasteKey); ok {
			return owner
		}
		return target
	}
	mod := k.Mod & ^(tea.ModCapsLock | tea.ModNumLock)
	if (k.Code != 'v' || mod != tea.ModCtrl) && (k.Code != 0x16 || mod != 0) {
		return target
	}
	s, ok := target.(*term.Session)
	if !ok || s.Host() == nil || !s.Host().CanPasteImage() {
		return target
	}
	paste := newImagePasteKey(s)
	if m.pastes == nil {
		m.pastes = make(map[*term.Session][]*imagePasteKey)
	}
	m.pastes[s] = append(m.pendingPastes(s), paste)
	return paste
}
