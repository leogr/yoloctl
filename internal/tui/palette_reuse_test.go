package tui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/panes"
	"github.com/leogr/yoloctl/internal/tui/tabs"
	"github.com/leogr/yoloctl/internal/tui/term"
)

// reuseModel is a TUI on space dev whose new views run `true` (never the
// test binary): a view it opens is a new tab.
func reuseModel(t *testing.T) *model {
	t.Helper()
	old := executable
	t.Cleanup(func() { executable = old })
	executable = func() (string, error) { return truePath(t), nil }
	m := newTestModel(t, 100, 26)
	m.ctxSpace = "dev"
	return m
}

// openPane adds a running pane in a new tab as startPane leaves it: argv
// pinned, opened argv the same (registered, when given, replaces Args).
func openPane(t *testing.T, m *model, typed []string, registered ...string) (*tabs.Tab, *panes.Pane) {
	t.Helper()
	pinned := m.pinLaunchArgs(typed)
	p := &panes.Pane{Session: paneSession(t, 24, 100, "sleep", "30"), Args: pinned, Opened: slices.Clone(pinned), Command: "yoloctl " + strings.Join(pinned, " ")}
	if registered != nil {
		p.Args = registered
	}
	tab := tabs.New(p)
	m.tabs.Add(tab)
	m.layoutTab(tab)
	return tab, p
}

// typed dispatches a palette line from the first tab.
func typed(m *model, line string) {
	m.tabs.Select(0)
	m.focusPalette = true
	m.headerStatus = ""
	_ = m.dispatch(strings.Fields(line))
}

const reuseHint = " · ^Q c opens it again in a new tab"

func TestPaletteBringsAnOpenAttachForward(t *testing.T) {
	for _, line := range []string{"box attach coder", "attach coder", "box attach coder --space dev", "box attach --space=dev coder"} {
		m := reuseModel(t)
		openPane(t, m, []string{"space", "view"}) // tab 1
		tab, p := openPane(t, m, []string{"box", "attach", "coder"})
		typed(m, line)
		if len(m.tabs.Tabs) != 2 || m.tabs.Current() != tab || tab.Focused() != p || m.focusPalette {
			t.Fatalf("%q: tabs %d active %d palette %v", line, len(m.tabs.Tabs), m.tabs.Active, m.focusPalette)
		}
		if want := "already open" + reuseHint; m.headerStatus != want {
			t.Fatalf("%q: notice %q, want %q", line, m.headerStatus, want)
		}
	}
}

func TestPaletteOpensAnotherViewAnew(t *testing.T) {
	for _, c := range []struct {
		name, line string
		exited     bool
	}{
		{"another space", "box attach coder --space lab", false},
		{"another flag", "box attach coder --passthrough", false},
		{"an ended view", "box attach coder", true},
		{"a shell (Q1)", "box exec coder -- bash", false},
	} {
		m := reuseModel(t)
		openPane(t, m, []string{"space", "view"})
		open := []string{"box", "attach", "coder"}
		if strings.HasPrefix(c.line, "box exec") {
			open = strings.Fields(c.line)
		}
		_, p := openPane(t, m, open)
		p.Exited = c.exited
		typed(m, c.line)
		if len(m.tabs.Tabs) != 3 {
			t.Fatalf("%s: %d tabs, want a new one (notice %q)", c.name, len(m.tabs.Tabs), m.headerStatus)
		}
	}
}

// Q1 (b): every live command is reused, a shell too.
func TestPaletteReusesEveryLiveCommandWhenAsked(t *testing.T) {
	old := reuseEveryLiveCommand
	t.Cleanup(func() { reuseEveryLiveCommand = old })
	reuseEveryLiveCommand = true
	m := reuseModel(t)
	openPane(t, m, []string{"space", "view"})
	tab, _ := openPane(t, m, []string{"box", "exec", "coder", "--", "bash"})
	typed(m, "box exec coder -- bash")
	if len(m.tabs.Tabs) != 2 || m.tabs.Current() != tab {
		t.Fatalf("tabs %d active %d", len(m.tabs.Tabs), m.tabs.Active)
	}
}

func TestPaletteReusesChatSpaceViewAndAFollowedLog(t *testing.T) {
	for _, line := range []string{"chat", "space view", "box logs coder -f", "box logs coder -f --log-level debug",
		"space logs dev --unit yoloctl-session-coder.service -f", "space logs --host -f", "space logs dev -f"} {
		m := reuseModel(t)
		openPane(t, m, []string{"box", "attach", "other"})
		tab, _ := openPane(t, m, strings.Fields(line))
		typed(m, line)
		if len(m.tabs.Tabs) != 2 || m.tabs.Current() != tab {
			t.Fatalf("%q: tabs %d active %d", line, len(m.tabs.Tabs), m.tabs.Active)
		}
	}
}

// Q2: an empty pane in the current tab takes the command; with the other
// answer the open view comes forward and the empty pane stays.
func TestPaletteEmptyPaneFirst(t *testing.T) {
	old := emptyPaneFirst
	t.Cleanup(func() { emptyPaneFirst = old })
	for _, first := range []bool{true, false} {
		emptyPaneFirst = first
		m := reuseModel(t)
		home, _ := openPane(t, m, []string{"space", "view"})
		tab, _ := openPane(t, m, []string{"box", "attach", "coder"})
		if err := home.Layout.Split(false, &panes.Pane{}); err != nil {
			t.Fatal(err)
		}
		m.layoutTab(home)
		e := home.Layout.Empty()
		typed(m, "box attach coder")
		if first && (home.Layout.Empty() != nil || m.tabs.Current() != home || len(m.tabs.Tabs) != 2) {
			t.Fatalf("Q2 (a): the empty pane takes it: empty %v active %d", home.Layout.Empty(), m.tabs.Active)
		}
		if !first && (home.Layout.Empty() != e || m.tabs.Current() != tab) {
			t.Fatalf("Q2 (b): reuse first: empty %v active %d", home.Layout.Empty(), m.tabs.Active)
		}
	}
}

// The focused copy wins over another, and a match behind a zoomed sibling
// is shown: the zoom ends.
func TestPaletteFocusedCopyAndZoom(t *testing.T) {
	m := reuseModel(t)
	tab, left := openPane(t, m, []string{"box", "attach", "coder"})
	pinned := m.pinLaunchArgs([]string{"box", "attach", "coder"})
	p := &panes.Pane{Session: paneSession(t, 24, 100, "sleep", "30"), Args: pinned, Opened: slices.Clone(pinned)}
	tab.Layout.Resize(200, 40)
	if err := tab.Layout.Split(false, p); err != nil { // two copies side by side
		t.Fatal(err)
	}
	tab.Layout.SetFocus(p)
	m.focusPalette = true
	_ = m.dispatch([]string{"box", "attach", "coder"})
	if tab.Focused() != p || m.headerStatus != "" { // already in front: no message
		t.Fatalf("the focused copy: left %v, %q", tab.Focused() == left, m.headerStatus)
	}

	m = reuseModel(t)
	openPane(t, m, []string{"space", "view"})
	tab, p = openPane(t, m, []string{"box", "attach", "coder"})
	sibling := &panes.Pane{Session: paneSession(t, 24, 100, "sleep", "30"), Args: []string{"space", "ls"}}
	tab.Layout.Resize(200, 40)
	if err := tab.Layout.Split(false, sibling); err != nil {
		t.Fatal(err)
	}
	tab.Layout.SetFocus(sibling)
	tab.Layout.ToggleZoom()
	typed(m, "box attach coder")
	if tab.Layout.Zoomed() != nil || tab.Focused() != p || m.tabs.Current() != tab || m.focusPalette || m.headerStatus != "already open"+reuseHint {
		t.Fatalf("zoom %v focus %v active %d", tab.Layout.Zoomed(), tab.Focused() == p, m.tabs.Active)
	}
}

// zoomedSibling splits tab beside its pane with another one, focused and
// zoomed, which hides the first.
func zoomedSibling(t *testing.T, tab *tabs.Tab) *panes.Pane {
	t.Helper()
	sibling := &panes.Pane{Session: paneSession(t, 24, 100, "sleep", "30"), Args: []string{"space", "view"}}
	tab.Layout.Resize(200, 40)
	if err := tab.Layout.Split(false, sibling); err != nil {
		t.Fatal(err)
	}
	tab.Layout.SetFocus(sibling)
	tab.Layout.ToggleZoom()
	return sibling
}

// A click in chat, space view or Follow on what is already open behind a
// zoomed pane shows it: the keyboard never stays in the other pane.
func TestRequestShowsAViewBehindAZoom(t *testing.T) {
	target := filelink.Target{Mode: "vm", Space: "dev", Root: "/p", Path: "/p/a.md"}
	for name, tc := range map[string]struct {
		args    []string
		request func(m *model, from *term.Session)
	}{
		"attach": {[]string{"box", "attach", "coder", "--space", "dev"}, func(m *model, from *term.Session) {
			m.handleTabRequest(termio.TabRequest{Op: "attach", Space: "dev", Box: "coder"}, false, from)
		}},
		"file": {followTargetArgs(target), func(m *model, from *term.Session) {
			m.handleFollowRequest(termio.FollowRequest(target), &filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"}, from)
		}},
	} {
		for _, background := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, background %v", name, background), func(t *testing.T) {
				m := reuseModel(t)
				tab, p := openPane(t, m, tc.args)
				from := zoomedSibling(t, tab)
				if background {
					_, from = openPane(t, m, []string{"space", "view"})
				}
				m.focusPalette = false
				tc.request(m, from.Session)
				if tab.Layout.Zoomed() != nil || m.tabs.Current() != tab || tab.Focused() != p || p.Rect().W == 0 {
					t.Fatalf("zoom %v, active %d, focused %v, width %d", tab.Layout.Zoomed() != nil, m.tabs.Active, tab.Focused() == p, p.Rect().W)
				}
			})
		}
	}
}

// A command that fills an empty pane behind a zoomed one shows its view.
func TestFilledEmptyPaneBehindAZoomIsShown(t *testing.T) {
	for _, request := range []bool{false, true} {
		m := reuseModel(t)
		tab, first := openPane(t, m, []string{"space", "view"})
		tab.Layout.Resize(200, 40)
		if err := tab.Layout.Split(false, &panes.Pane{}); err != nil {
			t.Fatal(err)
		}
		m.layoutTab(tab)
		tab.Layout.SetFocus(first)
		tab.Layout.ToggleZoom()
		if request {
			m.handleTabRequest(termio.TabRequest{Op: "attach", Space: "dev", Box: "coder"}, false, first.Session)
		} else {
			typed(m, "box attach coder")
		}
		p := tab.Focused()
		if tab.Layout.Empty() != nil || tab.Layout.Zoomed() != nil || p == first || p.Rect().W == 0 || len(m.tabs.Tabs) != 1 {
			t.Fatalf("request %v: empty %v, zoom %v, first focused %v, tabs %d", request, tab.Layout.Empty() != nil, tab.Layout.Zoomed() != nil, p == first, len(m.tabs.Tabs))
		}
	}
}

func TestPaletteCommandsAndPrefixCNeverLook(t *testing.T) {
	m := reuseModel(t)
	openPane(t, m, []string{"space", "view"})
	openPane(t, m, []string{"box", "attach", "coder"})
	m.tabs.Select(0)
	m.newTab = &newTabIntent{}
	_ = m.dispatch([]string{"box", "attach", "coder"})
	if len(m.tabs.Tabs) != 3 {
		t.Fatalf("prefix c opens a second copy: %d tabs", len(m.tabs.Tabs))
	}
	executable = func() (string, error) { return "/bin/echo", nil }
	typed(m, "box list")
	waitFor(t, func() bool { return !m.console.Busy() })
	if m.tabs.Active != 0 || m.headerStatus != "" {
		t.Fatalf("a palette command looked: active %d %q", m.tabs.Active, m.headerStatus)
	}
}

// followArgs is a follow pane's argv after it registered its resolved file.
func followArgs(root, path string) []string {
	return []string{"follow", "--navigation-root", root, "--space", "dev", "--", path}
}

// A relative spelling can reuse only its freshly resolved bounded file.
func TestPaletteFollowNamesTheFileBroughtForward(t *testing.T) {
	old := ResolveRelativeFollow
	t.Cleanup(func() { ResolveRelativeFollow = old })
	target := filelink.Target{Mode: "vm", Space: "dev", Root: "/old", Path: "/old/docs/x.md", Origin: filelink.WorkdirOrigin}
	result := filelink.SearchResult{Matches: []filelink.Target{target}}
	ResolveRelativeFollow = func(_ context.Context, space, path string) filelink.SearchResult {
		if space != "dev" || path != "docs/x.md" {
			t.Fatalf("resolution %s %s", space, path)
		}
		return result
	}
	m := reuseModel(t)
	openPane(t, m, []string{"space", "view"})
	tab, _ := openPane(t, m, []string{"follow", "docs/x.md"}, followTargetArgs(target)...)
	resolve := func() {
		m.tabs.Select(0)
		m.focusPalette = true
		cmd := m.dispatch([]string{"follow", "docs/x.md"})
		if cmd == nil {
			t.Fatal("no asynchronous search")
		}
		_, _ = m.Update(cmd())
	}
	resolve()
	if m.tabs.Current() != tab || len(m.tabs.Tabs) != 2 || m.headerStatus != "follow /old/docs/x.md was already open"+reuseHint {
		t.Fatalf("active %d tabs %d %q", m.tabs.Active, len(m.tabs.Tabs), m.headerStatus)
	}
	result.Matches = append(result.Matches, filelink.Target{Mode: "vm", Space: "dev", Root: "/other", Path: "/other/docs/x.md", Origin: filelink.WorkdirOrigin})
	resolve()
	if m.tabs.Current() == tab || len(m.tabs.Tabs) != 3 {
		t.Fatal("new tie reused stale relative invocation")
	}
}

// The status takes the header's key hint until it fades (leogr's A), at
// 120 and 80 columns; an older status's expiry leaves a newer one.
func TestPaletteReuseStatusInTheHeaderFades(t *testing.T) {
	for _, width := range []int{120, 80} {
		m := reuseModel(t)
		_, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		openPane(t, m, []string{"space", "view"})
		openPane(t, m, []string{"box", "attach", "coder"})
		m.tabs.Select(0)
		m.focusPalette = true
		first := m.dispatch([]string{"box", "attach", "coder"})
		if first == nil {
			t.Fatal("no fade scheduled")
		}
		header := ansi.Strip(m.inputLine())
		if !strings.Contains(header, "already open · ^Q c opens it again in a new tab") || strings.Contains(header, "^Y palette") {
			t.Fatalf("%d columns: header %q", width, header)
		}
		older := headerStatusExpireMsg(m.headerStatusEpoch)
		m.tabs.Select(0)
		_ = m.dispatch([]string{"box", "attach", "coder"}) // a newer status
		_, _ = m.Update(older)
		if m.headerStatus == "" {
			t.Fatal("an older expiry cleared a newer status")
		}
		_, _ = m.Update(headerStatusExpireMsg(m.headerStatusEpoch))
		if header := ansi.Strip(m.inputLine()); m.headerStatus != "" || !strings.Contains(header, "^Y palette") {
			t.Fatalf("%d columns: after the fade %q", width, header)
		}
	}
}

// A pane's opened argv stays out of the saved layout and its change check:
// both are the same with or without it (archyFable, build plan point 2).
func TestOpenedArgvIsNeverSaved(t *testing.T) {
	m := reuseModel(t)
	openPane(t, m, []string{"space", "view"})
	_, p := openPane(t, m, []string{"follow", "docs/x.md"}, followArgs("/project", "/project/docs/x.md")...)
	saved, state := layoutFingerprint(m.snapshotLayout("dev", "disk")), m.layoutSignature()
	p.Opened = []string{"follow", "--space", "dev", "elsewhere.md"}
	if layoutFingerprint(m.snapshotLayout("dev", "disk")) != saved || m.layoutSignature() != state {
		t.Fatal("the opened argv changed the saved layout or its change check")
	}
	if saved == "" || !strings.Contains(saved, "/project/docs/x.md") {
		t.Fatalf("setup: the layout saves the registered argv: %q", saved)
	}
}

// A followed log is reused only for the identical command: a bare --host
// (every space) is not the same view as --host with a space name, nor are
// other units or levels (archyAstra r1 1).
func TestPaletteFollowedLogsStayDistinct(t *testing.T) {
	for _, c := range []struct{ open, typed string }{
		{"space logs --host -f", "space logs --host dev -f"},
		{"space logs dev --unit a.service -f", "space logs dev --unit b.service -f"},
		{"box logs coder -f --log-level debug", "box logs coder -f"},
	} {
		m := reuseModel(t)
		openPane(t, m, []string{"space", "view"})
		openPane(t, m, strings.Fields(c.open))
		typed(m, c.typed)
		if len(m.tabs.Tabs) != 3 {
			t.Fatalf("%q with %q open: %d tabs, want a new one", c.typed, c.open, len(m.tabs.Tabs))
		}
	}
}

// The next submission clears a reuse's status: prefix c and the same line
// open a new tab with no "already open" left in the header (archyAstra r1 2).
func TestPaletteNextLineClearsTheReuseStatus(t *testing.T) {
	old := ResolveRelativeFollow
	t.Cleanup(func() { ResolveRelativeFollow = old })
	target := filelink.Target{Mode: "vm", Space: "dev", Root: "/old", Path: "/old/docs/x.md", Origin: filelink.WorkdirOrigin}
	ResolveRelativeFollow = func(context.Context, string, string) filelink.SearchResult {
		return filelink.SearchResult{Matches: []filelink.Target{target}}
	}
	m := reuseModel(t)
	openPane(t, m, []string{"space", "view"})
	openPane(t, m, []string{"follow", "docs/x.md"}, followTargetArgs(target)...)
	m.tabs.Select(0)
	m.focusPalette = true
	cmd := m.dispatch([]string{"follow", "docs/x.md"})
	if cmd == nil {
		t.Fatal("no asynchronous resolver")
	}
	m.Update(cmd())
	if m.headerStatus == "" {
		t.Fatal("setup: no status")
	}
	m.tabs.Select(0)
	m.focusPalette = true
	m.newTab = &newTabIntent{}
	_ = m.dispatch([]string{"follow", "docs/x.md"})
	if len(m.tabs.Tabs) != 3 || m.headerStatus != "" || strings.Contains(ansi.Strip(m.inputLine()), "already open") {
		t.Fatalf("tabs %d status %q", len(m.tabs.Tabs), m.headerStatus)
	}
}

// leogr's answers are the shipped defaults: run with the package's own
// switches, an empty pane in the current tab takes the command (Q2 a) and a
// shell opens anew (Q1 a) (archyFable r2 1).
func TestPaletteDefaultsAreLeogrsAnswers(t *testing.T) {
	m := reuseModel(t)
	home, _ := openPane(t, m, []string{"space", "view"})
	openPane(t, m, []string{"box", "attach", "coder"})
	openPane(t, m, []string{"box", "exec", "coder", "--", "bash"})
	if err := home.Layout.Split(false, &panes.Pane{}); err != nil {
		t.Fatal(err)
	}
	m.layoutTab(home)
	typed(m, "box attach coder")
	if home.Layout.Empty() != nil || m.tabs.Current() != home || len(m.tabs.Tabs) != 3 {
		t.Fatalf("Q2 a: the empty pane takes it: empty %v active %d tabs %d", home.Layout.Empty() != nil, m.tabs.Active, len(m.tabs.Tabs))
	}
	typed(m, "box exec coder -- bash")
	if len(m.tabs.Tabs) != 4 {
		t.Fatalf("Q1 a: a shell opens anew: %d tabs", len(m.tabs.Tabs))
	}
}

// B2a's view key holds follow's format: a typed --format text line opens
// anew beside the Markdown view of the same file, and the other way round;
// the same format, explicit or by the extension, brings the view forward,
// also after the pane registered its resolved file with the flag.
func TestPaletteFollowFormatsStaySeparate(t *testing.T) {
	text := []string{"follow", "--navigation-root", "/p", "--space", "dev", "--format", "text", "--", "/p/notes.md"}
	for _, c := range []struct {
		open, typed string
		registered  []string
		reuse       bool
	}{
		{"follow /p/notes.md", "follow --format text /p/notes.md", nil, false},
		{"follow /p/notes.md", "follow --format markdown /p/notes.md", nil, true},
		{"follow /p/notes.md", "follow --format text /p/notes.md", followArgs("/p", "/p/notes.md"), false},
		{"follow --format text /p/notes.md", "follow /p/notes.md", nil, false},
		{"follow --format text /p/notes.md", "follow --format text /p/notes.md", nil, true},
		{"follow --format text /p/notes.md", "follow /p/notes.md", text, false},
		{"follow --format text /p/notes.md", "follow --format text /p/notes.md", text, true},
	} {
		m := reuseModel(t)
		openPane(t, m, []string{"space", "view"})
		tab, _ := openPane(t, m, strings.Fields(c.open), c.registered...)
		typed(m, c.typed)
		if reused := len(m.tabs.Tabs) == 2 && m.tabs.Current() == tab; reused != c.reuse {
			t.Fatalf("%q with %q open (registered %v): reused %v, want %v (tabs %d)", c.typed, c.open, c.registered, reused, c.reuse, len(m.tabs.Tabs))
		}
	}
}

func TestPaletteRootedRelativeFollowDoesNotSearchOtherProjects(t *testing.T) {
	old := ResolveRelativeFollow
	t.Cleanup(func() { ResolveRelativeFollow = old })
	target := filelink.Target{Mode: "vm", Space: "dev", Root: "/p/b", Path: "/p/b/report.md", Origin: filelink.GrantOrigin}
	for _, flag := range []string{"--link-root", "--navigation-root"} {
		for _, existing := range []bool{false, true} {
			t.Run(flag+"/"+strconv.FormatBool(existing), func(t *testing.T) {
				calls := 0
				ResolveRelativeFollow = func(context.Context, string, string) filelink.SearchResult {
					calls++
					return filelink.SearchResult{Matches: []filelink.Target{target}}
				}
				m := reuseModel(t)
				openPane(t, m, []string{"space", "view"})
				if existing {
					openPane(t, m, []string{"follow", "report.md"}, followTargetArgs(target)...)
				}
				m.tabs.Select(0)
				m.focusPalette = true
				args := []string{"follow", "--space", "dev", flag, "/p/a", "--", "report.md"}
				if cmd := m.dispatch(args); cmd != nil {
					m.Update(cmd())
				}
				if calls != 0 {
					t.Fatal("rooted invocation used fresh space search")
				}
				pane := m.tabs.Current().Focused()
				v, ok := parseReopenView(pane.Opened)
				if !ok || v.path != "report.md" || flag == "--link-root" && v.root != "/p/a" || flag == "--navigation-root" && v.navigationRoot != "/p/a" {
					t.Fatalf("changed invocation: %v", pane.Opened)
				}
			})
		}
	}
}

func TestPalettePendingRelativeFollowSurvivesNextSubmission(t *testing.T) {
	old := ResolveRelativeFollow
	t.Cleanup(func() { ResolveRelativeFollow = old })
	ResolveRelativeFollow = func(_ context.Context, space, path string) filelink.SearchResult {
		return filelink.SearchResult{Matches: []filelink.Target{{Mode: "vm", Space: space, Root: "/p", Path: "/p/" + path, Origin: filelink.DefaultOrigin}}}
	}
	m := reuseModel(t)
	openPane(t, m, []string{"space", "view"})
	first := m.dispatch([]string{"follow", "a.md"})
	second := m.dispatch([]string{"follow", "b.md"})
	if first == nil || second == nil {
		t.Fatal("missing async resolution")
	}
	m.Update(second())
	m.Update(first())
	if len(m.tabs.Tabs) != 3 {
		t.Fatalf("one submission was lost: %d tabs", len(m.tabs.Tabs))
	}
}
