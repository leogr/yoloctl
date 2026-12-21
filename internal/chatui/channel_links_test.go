package chatui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// channelActs lists the #names line n of message id acts on, as text.
func channelActs(m *Model, id string, n int) []string {
	dl := lineOf(m, id, n)
	var out []string
	for _, p := range dl.Pieces {
		if p.Act.Kind == actChannel {
			out = append(out, dl.Text[p.Start:p.End]+"="+p.Act.Value)
		}
	}
	return out
}

func channelLinkModel(t *testing.T, text string) (*Model, *[]Action) {
	t.Helper()
	m, _, actions, _ := selectionModel(t)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.Update(IncomingMsg{Message: Message{ID: "c1", Account: "mo", Nick: "opus", Text: text}})
	m.View()
	return m, actions
}

// fix-markdown-rendering-all §4: a whole #name of a selectable channel in
// rendered prose is a link; its spelling stays.
func TestChannelLinkTokens(t *testing.T) {
	m, _ := channelLinkModel(t, "see (#Build), #other and #build-extra foo#other x.md#other ## #other. `#other` [#other](https://example.org) \\#other #nope")
	got := strings.Join(channelActs(m, "c1", 0), " ")
	if got != "#Build=#build #other=#other #other=#other" {
		t.Fatalf("channel links: %q in %q", got, lineOf(m, "c1", 0).Text)
	}
}

func TestChannelLinkSelects(t *testing.T) {
	m, actions := channelLinkModel(t, "go to #build or #other")
	cells := targetCells(m, actChannel, "#other")
	if len(cells) != 1 {
		t.Fatalf("targets %v", cells)
	}
	clickAt(m, cells[0][0], cells[0][1])
	if m.name != "#other" || len(*actions) != 0 {
		t.Fatalf("a joined channel is selected at once: %s %+v", m.name, *actions)
	}
	press(m, '1', tea.ModAlt)
	m.View()
	cells = targetCells(m, actChannel, "#build")
	if len(cells) != 1 {
		t.Fatalf("targets %v", cells)
	}
	clickAt(m, cells[0][0], cells[0][1])
	if len(*actions) != 1 || (*actions)[0].Kind != "join" || (*actions)[0].Channel != "#build" {
		t.Fatalf("a permitted unjoined channel joins: %+v", *actions)
	}
	clickAt(m, cells[0][0], cells[0][1])
	if len(*actions) != 1 {
		t.Fatalf("a pending join sends no other: %+v", *actions)
	}
}

// A channel that stops being selectable turns plain at the next paint, and
// a target painted before that does nothing.
func TestChannelLinkFollowsTheCatalog(t *testing.T) {
	m, actions := channelLinkModel(t, "see #other")
	cells := targetCells(m, actChannel, "#other")
	if len(cells) != 1 {
		t.Fatalf("targets %v", cells)
	}
	m.Update(MembershipMsg{Channel: "#other", State: "unknown"})
	if got := channelActs(m, "c1", 0); len(got) != 0 {
		t.Fatalf("an unknown membership stays plain: %v", got)
	}
	m.Update(tea.MouseClickMsg{X: cells[0][0], Y: cells[0][1], Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: cells[0][0], Y: cells[0][1], Button: tea.MouseLeft})
	if m.name != "#space" || len(*actions) != 0 {
		t.Fatalf("a stale target acted: %s %+v", m.name, *actions)
	}
	m.Update(MembershipMsg{Channel: "#other", State: "joined"})
	if got := channelActs(m, "c1", 0); len(got) != 1 {
		t.Fatalf("selectable again: %v", got)
	}
	m.Update(CatalogMsg{Generation: 3, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}}})
	if got := channelActs(m, "c1", 0); len(got) != 0 {
		t.Fatalf("a channel gone from the catalog stays plain: %v", got)
	}
}

// Another identity under the same name is not the channel the view shows.
func TestChannelLinkNeedsTheSameIdentity(t *testing.T) {
	m, _ := channelLinkModel(t, "see #other")
	m.Update(CatalogMsg{Generation: 3, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}, {Name: "#other", ID: "id-1"}}})
	if got := channelActs(m, "c1", 0); len(got) != 1 {
		t.Fatalf("bound identity: %v", got)
	}
	m.Update(CatalogMsg{Generation: 4, Default: "#space", Channels: []ChannelInfo{{Name: "#space"}, {Name: "#build"}, {Name: "#other", ID: "id-2"}}})
	if got := channelActs(m, "c1", 0); len(got) != 0 {
		t.Fatalf("a replaced channel stays plain: %v", got)
	}
}

func TestChannelLinkNotInSourceView(t *testing.T) {
	m, _ := channelLinkModel(t, "see #other")
	m.source = true
	m.touch()
	if got := channelActs(m, "c1", 0); len(got) != 0 {
		t.Fatalf("source view: %v", got)
	}
}

func TestChannelLinkInStyledCode(t *testing.T) {
	m, _ := channelLinkModel(t, "**`look #other now`**")
	if got := channelActs(m, "c1", 0); len(got) != 0 {
		t.Fatalf("channel action inside styled code: %v", got)
	}
	if got := lineOf(m, "c1", 0).Text; got != "look #other now" {
		t.Fatalf("styled code: %q", got)
	}
	for _, tc := range []struct{ name, code string }{
		{"plain", "`look `` #build now`"},
		{"bold", "**`look `` #build now`**"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, actions := channelLinkModel(t, tc.code+" or #build")
			line := lineOf(m, "c1", 0)
			if got := strings.Join(channelActs(m, "c1", 0), " "); got != "#build=#build" {
				t.Errorf("expected only the prose channel action: %q", got)
			}
			first := strings.Index(line.Text, "#build")
			x, y := cellOf(t, m, "server:c1", 0, first+1)
			clickAt(m, x, y)
			if len(*actions) != 0 {
				t.Fatalf("click in code joined a channel: %+v", *actions)
			}
			if line.Text != "look `` #build now or #build" {
				t.Fatalf("code and prose rendering: %q", line.Text)
			}
			x, y = cellOf(t, m, "server:c1", 0, strings.LastIndex(line.Text, "#build")+1)
			clickAt(m, x, y)
			if len(*actions) != 1 || (*actions)[0].Kind != "join" || (*actions)[0].Channel != "#build" {
				t.Fatalf("prose channel did not join: %+v", *actions)
			}
		})
	}
}
