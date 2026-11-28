package tui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/term"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// browserReply is one waiting browser reply: its host listener and the pane that
// asked for it. It keeps going if the pane moves; a reattach ends it, with
// a notice.
type browserReply struct {
	server  *callbackServer
	surface *term.Session
	box     string
}

type replyRefusedMsg struct {
	prompt browserPrompt
	reason string
}

type replyWaitingMsg struct {
	surface *term.Session
	id      string
	server  *callbackServer
	box     string
}

type replyEndedMsg struct {
	id      string
	box     string
	outcome callbackOutcome
}

// siteOrigin is what the person is told about a page that asks for a browser reply: its site, not
// its query.
func siteOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// replyBox names the box of the pane that asked, for the person.
func (m *model) replyBox(s *term.Session) string {
	if s != nil {
		if target, ok := s.ResumeTarget(); ok && target.Box != "" {
			return target.Box
		}
	}
	if _, p := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == s }); p != nil {
		return strings.Join(strings.Fields(ansi.Strip(p.Title())), " ")
	}
	return "this box"
}

// verifyBrowserReply runs the person's Receive in the order the reply needs:
// the holder verifies the program while its helper waits; only after an ok
// does the window bind the port and open the page, then it confirms.
func (m *model) verifyBrowserReply(prompt browserPrompt) tea.Cmd {
	m.finishBrowserPrompt(prompt.surface, prompt.request.ID)
	intent, box := *prompt.callback, m.replyBox(prompt.surface)
	return func() tea.Msg {
		id, host := prompt.request.ID, prompt.surface.Host()
		fail := func(err error) tea.Msg {
			_ = host.ReplyBrowser(id, err)
			return browserFinishedMsg{surface: prompt.surface, id: id, err: err}
		}
		replies, err := host.ExpectCallback(id)
		if err != nil {
			return fail(err)
		}
		if err := host.ReplyBrowserVerify(id); err != nil {
			return browserFinishedMsg{surface: prompt.surface, id: id, err: err}
		}
		var verdict string
		var reason string
		select {
		case v, ok := <-replies:
			if !ok {
				return browserFinishedMsg{surface: prompt.surface, id: id, err: errors.New("the window detached before the program was checked")}
			}
			verdict, reason = v.Verified, v.Reason
		case <-prompt.done:
			return browserFinishedMsg{surface: prompt.surface, id: id, err: errors.New("browser request expired")}
		}
		if verdict != "ok" {
			if reason == "" {
				reason = fmt.Sprintf("yoloctl could not check the program on port %d", intent.Port)
			}
			return replyRefusedMsg{prompt: prompt, reason: reason}
		}
		ln, err := bindCallback(intent.Port)
		if err != nil {
			return fail(err)
		}
		server := newCallbackServer(id, box, intent, host, replies, ln)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-prompt.done:
				cancel()
			case <-ctx.Done():
			}
		}()
		if err := openHostURL(ctx, prompt.request.URL); err != nil {
			server.stop(callbackOutcome{kind: "cancelled"})
			return fail(err)
		}
		if err := host.ReplyBrowserCallback(id, nil, true); err != nil {
			server.stop(callbackOutcome{kind: "cancelled"})
			return browserFinishedMsg{surface: prompt.surface, id: id, err: err}
		}
		server.markLaunched()
		return replyWaitingMsg{surface: prompt.surface, id: id, server: server, box: box}
	}
}

// replyRefused shows the prompt again without Receive: the program
// could not be checked, so only Open only or Cancel remain.
func (m *model) replyRefused(msg replyRefusedMsg) tea.Cmd {
	prompt := msg.prompt
	select {
	case <-prompt.done:
		return nil
	default:
	}
	prompt.callback, prompt.unreceivable = nil, strings.TrimSuffix(msg.reason, ".")
	if m.browserPrompts == nil {
		m.browserPrompts = make(map[*term.Session]browserPrompt)
	}
	m.browserPrompts[prompt.surface] = prompt
	m.showBrowserDialog()
	return func() tea.Msg {
		<-prompt.done
		return browserFinishedMsg{surface: prompt.surface, id: prompt.request.ID}
	}
}

// replyWaiting keeps the browser reply and shows it with a Cancel choice until
// it ends.
func (m *model) replyWaiting(msg replyWaitingMsg) tea.Cmd {
	if m.browserReplies == nil {
		m.browserReplies = make(map[string]*browserReply)
	}
	m.browserReplies[msg.id] = &browserReply{server: msg.server, surface: msg.surface, box: msg.box}
	m.postSurfaceNotice(msg.surface, prettylog.KindNotice, fmt.Sprintf("Waiting for the browser's reply on port %d for box %s", msg.server.intent.Port, msg.box))
	if n := len(m.notices); n > 0 {
		m.notices[n-1].reply = msg.id
	}
	server, id, box := msg.server, msg.id, msg.box
	return func() tea.Msg { return replyEndedMsg{id: id, box: box, outcome: <-server.done} }
}

func (m *model) replyEnded(msg replyEndedMsg) {
	delete(m.browserReplies, msg.id)
	// The waiting notice gives way to the outcome.
	for i := range m.notices {
		if m.notices[i].reply == msg.id {
			m.removeNotice(i)
			break
		}
	}
	kind, text := prettylog.KindNotice, ""
	switch msg.outcome.kind {
	case "delivered":
		kind, text = prettylog.KindOK, fmt.Sprintf("Browser reply delivered to box %s.", msg.box)
	case "too-large":
		kind, text = prettylog.KindOK, fmt.Sprintf("Browser reply delivered to box %s; its page was too large to show.", msg.box)
	case "unshown":
		kind, text = prettylog.KindOK, fmt.Sprintf("Browser reply delivered to box %s; its page could not be shown: %s.", msg.box, strings.TrimSuffix(msg.outcome.reason, "."))
	case "unknown":
		// The program may have received it: never shown as not delivered,
		// and never sent again.
		kind, text = prettylog.KindWarn, fmt.Sprintf("Browser reply to box %s: outcome unknown, %s.", msg.box, strings.TrimSuffix(msg.outcome.reason, "."))
	case "detached":
		kind, text = prettylog.KindWarn, fmt.Sprintf("The waiting browser reply for box %s ended when this window detached.", msg.box)
	case "cancelled":
		text = fmt.Sprintf("Browser reply for box %s cancelled.", msg.box)
		if msg.outcome.reason != "" {
			text = fmt.Sprintf("Browser reply for box %s ended: %s.", msg.box, strings.TrimSuffix(msg.outcome.reason, "."))
		}
	default:
		kind, text = prettylog.KindError, fmt.Sprintf("Browser reply not delivered to box %s: %s.", msg.box, strings.TrimSuffix(msg.outcome.reason, "."))
	}
	m.postNotice(kind, text)
}

// cancelBrowserReply is the waiting notice's Cancel.
func (m *model) cancelBrowserReply(id string) {
	if s := m.browserReplies[id]; s != nil {
		s.server.cancel()
	}
}
