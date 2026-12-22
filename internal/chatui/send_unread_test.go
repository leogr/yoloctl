package chatui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// Sending a draft returns to the latest messages, as the jump does: they are
// read then, with their mentions.
func TestSendingADraftFromScrollbackReadsTheChannel(t *testing.T) {
	r := newJumpRig(t, "#space", "#build")
	m := r.m
	r.history("#space", 1, 60)
	m.scrollUp(10)
	r.arrive("#space", 61, 62)
	m.Update(IncomingMsg{Message: Message{ID: mid(63), Channel: "#space", Nick: "peer", Account: "peer", Text: "@" + m.opts.Nick + " look"}})
	if m.follow || m.unread != 3 || m.unreadMentions != 1 {
		t.Fatalf("setup: follow=%v unread=%d mentions=%d", m.follow, m.unread, m.unreadMentions)
	}
	m.opts.Send = func(Outgoing) tea.Cmd { return nil }
	paste(m, "my answer")
	press(m, tea.KeyEnter, 0)
	if !m.follow || m.unread != 0 || m.unreadMentions != 0 {
		t.Fatalf("follow=%v unread=%d mentions=%d", m.follow, m.unread, m.unreadMentions)
	}
}

// A draft with an image is sent when its image is ready. That reads the
// channel only if the person sees its latest messages then.
func TestSendingAStagedDraftReadsOnlyAShownChannel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		away   func(*Model)
		unread int
	}{
		{"shown", func(*Model) {}, 0},
		{"another channel is shown", func(m *Model) { m.switchTo("#build") }, 1},
		{"Your call is shown", func(m *Model) { m.openYourCall() }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sends, h := stagedModel(t)
			m.Update(CatalogMsg{Generation: 2, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}}, Applied: true})
			paste(m, "look ")
			pasteImg(t, m, h, "png1")
			press(m, tea.KeyEnter, 0)
			tc.away(m)
			v := m.views["#space"]
			v.follow = false
			m.Update(IncomingMsg{Message: Message{ID: "new", Channel: "#space", Nick: "peer", Account: "peer", Text: "@" + m.opts.Nick + " look"}})
			if v.unread != 1 || v.unreadMentions != 1 {
				t.Fatalf("setup: unread=%d mentions=%d", v.unread, v.unreadMentions)
			}
			stagedOK(m, h, stagedA)
			if len(*sends) != 1 || v.unread != tc.unread || v.unreadMentions != tc.unread {
				t.Fatalf("sends=%d unread=%d mentions=%d", len(*sends), v.unread, v.unreadMentions)
			}
		})
	}
}
