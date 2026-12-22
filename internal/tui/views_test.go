package tui

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
)

func keyOf(command string) viewKey {
	args := strings.Fields(strings.TrimPrefix(command, "yoloctl "))
	return paneViewKey(&panes.Pane{Command: command, Args: args})
}

// The attach key ignores only argument order, --flag=value spelling and
// the attach alias; every other difference still opens another pane.
func TestViewKeyWidensOnlyOrderSpellingAndAlias(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"yoloctl box attach coder --space dev", "yoloctl box attach --space dev coder", true},
		{"yoloctl box attach coder --space dev", "yoloctl box attach coder --space=dev", true},
		{"yoloctl attach coder --space dev", "yoloctl box attach coder --space dev", true},
		{"yoloctl box attach coder --space dev", "yoloctl box attach coder --space prod", false},
		{"yoloctl box attach coder --space dev", "yoloctl box attach api --space dev", false},
		{"yoloctl box attach coder --space dev", "yoloctl box attach coder --space dev --no-autoupdate", false},
		{"yoloctl box attach coder --space dev", "yoloctl box attach coder --space dev --passthrough", false},
		{"yoloctl box attach coder --space dev", "yoloctl box attach coder --space dev --agent-session=new", false},
		{"yoloctl box attach coder --space dev --chat-room-id r --chat-member-id m1 --chat-box-id b", "yoloctl box attach coder --space dev --chat-room-id r --chat-member-id m2 --chat-box-id b", false},
		// The exact-session guards are part of the key.
		{"yoloctl box attach coder --space dev --chat-room-id r --chat-member-id m --chat-box-id b --chat-generation 3 --chat-holder 41@t", "yoloctl attach --space=dev coder --chat-room-id r --chat-member-id m --chat-box-id b --chat-generation 3 --chat-holder 41@t", true},
		{"yoloctl box attach coder --space dev --chat-room-id r --chat-member-id m --chat-box-id b --chat-generation 3 --chat-holder 41@t", "yoloctl box attach coder --space dev --chat-room-id r --chat-member-id m --chat-box-id b --chat-generation 4 --chat-holder 41@t", false},
		{"yoloctl box attach coder --space dev --chat-room-id r --chat-member-id m --chat-box-id b --chat-generation 3 --chat-holder 41@t", "yoloctl box attach coder --space dev --chat-room-id r --chat-member-id m --chat-box-id b --chat-generation 3 --chat-holder 42@t", false},
		// Unknown to the attach parser: the identical command text only.
		{"yoloctl box attach coder --space dev --unknown", "yoloctl box attach coder --space dev --unknown", true},
		{"yoloctl box attach coder --space dev --unknown", "yoloctl box attach --space dev coder --unknown", false},
		{"yoloctl box attach coder --space old --space dev", "yoloctl box attach coder --space dev", false},
		{"yoloctl box attach -- coder --space dev", "yoloctl box attach coder --space dev", false},
		{"yoloctl box logs coder --space dev", "yoloctl box logs coder --space dev", true},
		{"yoloctl box logs coder --space dev", "yoloctl box logs --space dev coder", false},
	} {
		if got := keyOf(tc.a).shows(keyOf(tc.b)); got != tc.same {
			t.Errorf("%q vs %q: same view %v, want %v", tc.a, tc.b, got, tc.same)
		}
	}
}

// Follow keeps today's rule: the same argv, or the same path, link root,
// space and host mode. Two notes.md under different roots stay apart.
func TestFollowViewKeyKeepsTodaysRule(t *testing.T) {
	a := filelink.Target{Mode: "space", Space: "dev", Root: "/workdir/a", Path: "/workdir/a/notes.md"}
	b := filelink.Target{Mode: "space", Space: "dev", Root: "/workdir/b", Path: "/workdir/b/notes.md"}
	pane := &panes.Pane{Args: followTargetArgs(a)}
	if !paneViewKey(pane).shows(followViewKey(a)) || paneViewKey(pane).shows(followViewKey(b)) {
		t.Fatal("a follow pane shows its own file only")
	}
	formatted := &panes.Pane{Args: []string{"follow", "--link-root", a.Root, "--space", "dev", "--format", "markdown", "--", a.Path}}
	if !paneViewKey(formatted).shows(followViewKey(a)) {
		t.Fatal("as today, the format does not make another view")
	}
}

// With two live copies, a request focuses the one in the current tab,
// then the first in tab order.
func TestTabRequestPrefersTheCurrentTabsCopy(t *testing.T) {
	m := &model{focusPalette: true}
	m.tabs.Add(testTab(nil, "yoloctl box attach api --space dev", false))
	m.tabs.Add(testTab(nil, "yoloctl space view", false))
	m.tabs.Add(testTab(nil, "yoloctl box attach --space=dev api", false))
	m.handleTabRequest(termio.TabRequest{Op: "attach", Space: "dev", Box: "api"}, false, nil)
	if m.tabs.Active != 2 || len(m.tabs.Tabs) != 3 {
		t.Fatalf("current tab's copy: active %d tabs %d", m.tabs.Active, len(m.tabs.Tabs))
	}
	m.tabs.Select(1)
	m.handleTabRequest(termio.TabRequest{Op: "attach", Space: "dev", Box: "api"}, false, nil)
	if m.tabs.Active != 0 || len(m.tabs.Tabs) != 3 {
		t.Fatalf("no copy in the current tab: the first in order; active %d", m.tabs.Active)
	}
}

// Tabs and panes keep their IDs while tabs are added, closed and moved.
func TestTabAndPaneIDsAreStable(t *testing.T) {
	var m tabs.Model
	a := testTab(nil, "yoloctl space view", false)
	b := testTab(nil, "yoloctl chat --space dev", false)
	m.Add(a)
	m.Add(b)
	if a.ID == 0 || b.ID == 0 || a.ID == b.ID {
		t.Fatalf("tab IDs %d %d", a.ID, b.ID)
	}
	b.Layout.Resize(100, 30)
	s := paneSession(t, 10, 40, "sleep", "30")
	t.Cleanup(s.Close)
	p := &panes.Pane{ID: 7, Session: s, Command: "yoloctl box logs api --space dev", Args: []string{"box", "logs", "api", "--space", "dev"}}
	if err := b.Layout.Split(true, p); err != nil {
		t.Fatal(err)
	}
	moved, err := m.Break(b, p)
	if err != nil {
		t.Fatal(err)
	}
	if moved.Focused() != p || p.ID != 7 || moved.ID == a.ID || moved.ID == b.ID {
		t.Fatalf("moved pane %d in new tab %d", p.ID, moved.ID)
	}
	m.CloseTab(a)
	if b.ID != 2 || moved.ID != 3 {
		t.Fatalf("closing a tab renumbers nothing: %d %d", b.ID, moved.ID)
	}
}

// A request focuses a live copy: a copy whose session ended (its exit event
// still queued) and a copy with a repeated flag are not the asked view.
func TestAttachRequestSelectsALiveCompatibleCopy(t *testing.T) {
	const canonical = "yoloctl box attach coder --space dev"
	for _, tc := range []struct {
		name, current string
		end           bool
	}{
		{"ended before its exit event", canonical, true},
		{"repeated space flag", "yoloctl box attach coder --space old --space dev", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestModel(t, 100, 30)
			s := paneSession(t, 20, 80, "cat")
			t.Cleanup(s.Close)
			first := testTab(s, canonical, false)
			m.tabs.Add(first)
			argv := "cat"
			if tc.end {
				argv = "true"
			}
			other := paneSession(t, 20, 80, argv)
			t.Cleanup(other.Close)
			m.tabs.Add(testTab(other, tc.current, false))
			if tc.end {
				<-other.Done()
			}
			m.handleTabRequest(termio.TabRequest{Op: "attach", Space: "dev", Box: "coder"}, false, nil)
			if m.tabs.Current() != first {
				t.Fatalf("focused tab %d (%s), want the live canonical tab 1", m.tabs.Active+1, m.tabs.Current().Focused().Command)
			}
		})
	}
}

// A pane and its own opener argv have one key, Follow included.
func TestOpenerAndPaneShareTheirKey(t *testing.T) {
	m := newTestModel(t, 100, 30)
	for _, cmd := range []string{
		"yoloctl follow --host --link-root /workdir -- /workdir/notes.md",
		"yoloctl box attach coder --space dev",
		"yoloctl box logs coder --space dev",
	} {
		s := paneSession(t, 20, 80, "cat")
		t.Cleanup(s.Close)
		tab := testTab(s, cmd, false)
		m.tabs.Add(tab)
		if got, _ := m.findView(openerViewKey(tab.Focused().Args), live); got != tab {
			t.Fatalf("%s: its opener does not find its pane", cmd)
		}
	}
}

// Two panes of one file under different navigation roots are two views:
// their relative links resolve differently.
func TestFollowKeyKeepsTheNavigationRoot(t *testing.T) {
	m := newTestModel(t, 100, 30)
	var tabsOf []*tabs.Tab
	for _, root := range []string{"/project/docs", "/project"} {
		s := paneSession(t, 20, 80, "cat")
		t.Cleanup(s.Close)
		tab := testTab(s, "yoloctl follow --navigation-root "+root+" --host -- /project/docs/notes.md", false)
		m.tabs.Add(tab)
		tabsOf = append(tabsOf, tab)
	}
	for _, tab := range tabsOf {
		if got, _ := m.findView(openerViewKey(tab.Focused().Args), live); got != tab {
			t.Fatalf("navigation root %v: found another pane", tab.Focused().Args)
		}
	}
}
