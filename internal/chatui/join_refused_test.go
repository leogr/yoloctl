package chatui

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// A refused join names the command that shows who has access, for the space
// this chat reads: another one may be the default.
func TestRefusedJoinNamesTheAccessCommandOfItsSpace(t *testing.T) {
	m, _, _ := channelModel(t)
	m.opts.Space = "other"
	m.Update(CatalogMsg{Generation: 2, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}, {Name: "#design"}}, Applied: true})
	paste(m, "/join #design")
	press(m, tea.KeyEnter, 0)
	if m.pending == nil || m.pending.Kind != "join" {
		t.Fatalf("setup: no join: %q", m.notice)
	}
	m.Update(ControlMsg{ID: m.pending.ID, Channel: "#design", Kind: "join", State: "refused", Code: CodeACLDenied, Err: errors.New("AIRC refused the channel action (473)")})
	const want = "The room does not give you access to #design. To check the channel's access settings, run yoloctl chat channel list --space other --json."
	if m.notice != want {
		t.Fatalf("got  %q\nwant %q", m.notice, want)
	}
}
