package tui

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/leogr/yoloctl/internal/filelink"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
	"github.com/leogr/yoloctl/internal/tui/term"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

type tabRequestMsg struct {
	generation uint64
	req        termio.TabRequest
	chat       bool
	navigation *filelink.Context
	source     *atomic.Pointer[term.Session]
	from       *term.Session // the requesting pane's session; nil if not yet known
}

// tabRequestHandler offers the private channel only to native views. File
// context registration is immutable and launch-bound. Participant attaches
// remain guarded for chat, plain for space view; follow cannot send attaches.
// Lifecycle resume metadata is handled separately by Session.
func (m *model) tabRequestHandler(args []string, self *atomic.Pointer[term.Session], nav *atomic.Pointer[filelink.Context]) func(termio.TabRequest) {
	view, parsed := parseReopenView(args)
	chat, isFollow := parsed && view.kind == "chat", parsed && view.kind == "follow"
	if !isSpaceView(args) && !chat && !isFollow {
		return nil
	}
	generation := m.spaceGeneration
	var navigation *filelink.Context
	return func(r termio.TabRequest) {
		if r.Op == "follow-context" {
			c, ok := navigationForSource(args, r)
			if navigation != nil || !ok {
				return
			}
			navigation = &c
			if nav != nil {
				nav.Store(navigation) // the pane's linked pictures read inside it
			}
			if m.program != nil {
				m.program.Send(tabRequestMsg{req: r, from: self.Load(), generation: generation, navigation: navigation, source: self})
			}
			return
		}
		present := r.Op == "present" || r.Op == "present-withdraw"
		if isFollow && r.Op != "follow" && !present || present && !chat && !isFollow {
			return // follow cannot attach; space view draws no fences
		}

		requestNavigation := navigation
		if navigation != nil && r.Op == "follow" && (chat || isFollow) {
			if t, err := r.FollowTarget(); err == nil && t.Origin != "" {
				requestNavigation = nil
				if VerifyFileOrigin != nil {
					ctx, cancel := context.WithTimeout(context.Background(), hostFailSafe)
					origin, err := VerifyFileOrigin(ctx, *navigation, t)
					cancel()
					if err == nil {
						requestNavigation = &origin
					}
				}
			} else if chat {
				requestNavigation = chatFollowOrigin(r, navigation, currentChatMount)
			}
		}
		if m.program != nil {
			m.program.Send(tabRequestMsg{req: r, chat: chat, from: self.Load(), generation: generation, navigation: requestNavigation, source: self})
		}
	}
}

var VerifyFileOrigin func(context.Context, filelink.Context, filelink.Target) (filelink.Context, error)

// This runs in the private tab reader, where grant I/O cannot hold the UI.
// The per-request context never replaces the pane's registered picture root.
func chatFollowOrigin(r termio.TabRequest, c *filelink.Context, mounted func(space, root string) bool) *filelink.Context {
	t, err := r.FollowTarget()
	if err != nil || c.Mode != "vm" || t.Mode != c.Mode || t.Space != c.Space {
		return nil
	}
	if c.Accept(t) {
		return c
	}
	origin := filelink.Context{Mode: c.Mode, Space: c.Space, Base: t.Root, Root: t.Root}
	if !origin.Accept(t) || !mounted(t.Space, t.Root) {
		return nil
	}
	return &origin
}

func currentChatMount(space, root string) bool {
	boot, err := spaceconfig.LoadBootstrap(space)
	if err != nil {
		return false
	}
	for _, mount := range boot.Mounts {
		if mount.Source == root {
			return true
		}
	}
	return false
}

func isChatView(args []string) bool {
	if len(args) == 0 || args[0] != "chat" {
		return false
	}
	view, ok := parseReopenView(args)
	return ok && view.kind == "chat"
}

func (m *model) handleTabRequest(r termio.TabRequest, chat bool, from *term.Session) {
	var home *tabs.Tab
	if from != nil {
		home, _ = m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == from })
	}
	var args []string
	switch {
	case chat:
		switch {
		case r.ValidateChat() == nil:
			args = r.ChatAttachArgs()
		case r.ValidateExactSession() == nil:
			args = r.ExactSessionArgs() // a box outside the chat, by its exact session
		default:
			m.postTabNotice(home, prettylog.KindWarn, "chat sent an invalid attach request; nothing was opened")
			return
		}
	case r.Follow() || r.Chat() || r.Present() || r.NoAutoupdate || r.Passthrough || r.Op != "attach" || layout.ValidateExistingSpaceName(r.Space) != nil || layout.ValidateName("agentbox", r.Box) != nil:
		m.postTabNotice(home, prettylog.KindWarn, "space view sent an invalid request; nothing was opened")
		return
	default:
		args = []string{"box", "attach", r.Box, "--space", r.Space}
	}
	// The requesting pane's tab, as it is now: its empty pane takes the
	// attach. A request never moves an existing view.
	// A pane (in any tab) is reused only for the identical argv. For chat that
	// includes the identities the click just resolved afresh; any change opens
	// a new guarded attach, which validates again before it touches a session.
	if t, p := m.findView(openerViewKey(args), live); p != nil {
		m.activatePane(t, p)
		return
	}
	if home != nil && home.Layout.Empty() != nil {
		m.openView(args, home, home.Layout.Empty())
		return
	}
	m.openView(args, nil, nil)
}

// A local file always opens a new tab, never an empty attach placeholder.
func (m *model) handleFollowRequest(r termio.TabRequest, c *filelink.Context, from *term.Session) {
	if from == nil {
		return
	}
	home, p := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == from })
	if p == nil || p.Exited {
		return
	}
	select {
	case <-from.Done():
		return
	default:
	}
	t, err := r.FollowTarget()
	if err != nil || c == nil || !c.Accept(t) {
		m.postTabNotice(home, prettylog.KindWarn, "invalid local file request; nothing was opened")
		return
	}
	args := followTargetArgs(t)
	if tab, pane := m.findView(followViewKey(t), func(p *panes.Pane) bool { return p.Session != nil && live(p) }); pane != nil {
		m.activatePane(tab, pane)
		return
	}
	m.openView(args, nil, nil)
}

func followTargetArgs(t filelink.Target) []string { return followSourceArgs(t, true) }
func followSourceArgs(t filelink.Target, bounded bool) []string {
	flag := "--navigation-root"
	if bounded {
		flag = "--link-root"
	}
	args := []string{"follow", flag, t.Root}
	if t.Mode == "host" {
		args = append(args, "--host")
	} else {
		args = append(args, "--space", t.Space)
	}
	return append(args, "--", t.Path)
}
func (m *model) pinFollowSource(msg tabRequestMsg) {
	if msg.from == nil || msg.navigation == nil || msg.req.FollowPath == "" {
		return
	}
	_, p := m.tabs.Owner(func(p *panes.Pane) bool { return p.Session == msg.from })
	if p == nil {
		return
	}
	old, ok := parseReopenView(p.Args)
	if !ok || old.kind != "follow" {
		return
	}
	validated, valid := navigationForSource(p.Args, msg.req)
	if !valid || validated != *msg.navigation {
		return
	}
	t := filelink.Target{Mode: msg.navigation.Mode, Space: msg.navigation.Space, Root: msg.navigation.Root, Path: msg.req.FollowPath}
	if !msg.navigation.Accept(t) {
		return
	}
	args := followSourceArgs(t, msg.req.FollowBounded)
	if old.format != "" && old.format != "auto" {
		args = append(args[:len(args)-2], append([]string{"--format", old.format}, args[len(args)-2:]...)...)
	}
	p.Args = args
	p.Command = "yoloctl " + strings.Join(args, " ")
}

// Navigation registration comes only from the trusted native view's private
// channel. Pin it once against its launch mode/space and inherited boundary.
func navigationForSource(args []string, r termio.TabRequest) (filelink.Context, bool) {
	c, err := r.NavigationContext()
	if err != nil {
		return c, false
	}
	v, ok := parseReopenView(args)
	if !ok || v.kind != "chat" && v.kind != "follow" || v.space != c.Space || v.host != (c.Mode == "host") {
		return c, false
	}
	if v.kind == "chat" {
		return c, c.Base == c.Root && c.SpaceDefault == "" && r.FollowPath == ""
	}
	root := v.root
	if root == "" {
		root = v.navigationRoot
	}
	relativeSelection := !v.host && v.root == "" && v.navigationRoot == "" && relativeVMFollow(args)
	boundMatches := r.FollowBounded == (v.root != "") || relativeSelection && r.FollowBounded
	if !boundMatches || r.FollowPath == "" || root != "" && root != c.Root || filepath.IsAbs(v.path) && v.path != r.FollowPath {
		return c, false
	}
	return c, true
}
