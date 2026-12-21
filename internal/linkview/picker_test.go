package linkview

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

func TestInitialResolutionWaitsThenPinsOneFile(t *testing.T) {
	found := false
	search := &filelink.Search{
		Default:  filelink.Context{Mode: "vm", Space: "dev", Root: "/parent", Base: "/parent"},
		Grants:   func(context.Context) ([]string, error) { return []string{"/parent"}, nil },
		Workdirs: func(context.Context) ([]string, error) { return []string{"/parent/project"}, nil },
		Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
			out := map[filelink.Target]error{}
			for _, target := range targets {
				if found && target.Root == "/parent/project" {
					out[target] = nil
				} else {
					out[target] = errors.New("missing")
				}
			}
			return out, nil
		},
	}
	m := &initialResolution{ctx: t.Context(), search: search, input: filelink.Input{Value: "report.md", Literal: true}}
	_, _ = m.Update(m.Init()())
	if !strings.Contains(m.View().Content, "File not found in /parent, /parent/project. Watching for it.") || m.target.Path != "" {
		t.Fatal(m.View().Content)
	}
	found = true
	_, cmd := m.Update(resolveTick{})
	_, check := m.Update(cmd())
	_, quit := m.Update(check())
	if quit == nil || m.target.Path != "/parent/project/report.md" || m.target.Root != "/parent/project" {
		t.Fatal(m.target)
	}
}

func TestPickerRequiresDrawnChoiceAndRejectsRepeat(t *testing.T) {
	items := []filelink.Target{{Path: "/parent/one.md"}, {Path: "/parent/two.md"}}
	p := NewPicker(items)
	enter := tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})
	if index, _ := p.Handle(enter); index >= 0 {
		t.Fatal("undrawn selection")
	}
	p.View(24, 8, ansi.WcWidth, spaceview.NewTheme(true, nil, nil))
	repeated := enter
	repeated.IsRepeat = true
	if index, _ := p.Handle(repeated); index >= 0 {
		t.Fatal("repeat selected")
	}
	p.Handle(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	p.View(24, 8, ansi.WcWidth, spaceview.NewTheme(true, nil, nil))
	if index, cancel := p.Handle(enter); index != 1 || cancel {
		t.Fatal(index, cancel)
	}
}

func TestInitialLostChoiceWaitsForExplicitRefresh(t *testing.T) {
	m := &initialResolution{
		ctx: t.Context(), busy: true,
	}
	target := filelink.Target{Path: "/parent/project/report.md"}
	_, cmd := m.Update(checkedTarget{target: target, err: errors.New("missing"), chosen: true})
	if cmd != nil || !m.manualRetry || !strings.Contains(m.View().Content, "File unavailable. Press r to search again.") {
		t.Fatal(m.View().Content)
	}
	_, cmd = m.Update(resolveTick{})
	if cmd != nil || m.target.Path != "" {
		t.Fatal("lost choice automatically searched other origins")
	}
}

func TestInitialParentRelativeOutsideGrantHasRemedy(t *testing.T) {
	grants := []string{"/p/project", "/sibling"}
	probes := 0
	found := false
	search := &filelink.Search{
		Default: filelink.Context{Mode: "vm", Space: "dev", Root: "/p/project", Base: "/p/project"},
		Grants:  func(context.Context) ([]string, error) { return grants, nil },
		Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
			out := map[filelink.Target]error{}
			for _, target := range targets {
				probes++
				if target.Path != "/p/outside.md" {
					t.Fatal("searched a namesake", target)
				}
				if found {
					out[target] = nil
				} else {
					out[target] = errors.New("missing")
				}
			}
			return out, nil
		},
	}
	input := filelink.Input{Value: "../outside.md", Literal: true}
	result := search.FindInputs(t.Context(), []filelink.Input{input})[input]
	if !errors.Is(result.Err, filelink.ErrSearchRootUnavailable) || probes != 0 {
		t.Fatalf("outside path: %+v probes=%d", result, probes)
	}
	m := &initialResolution{ctx: t.Context(), search: search, input: input, result: result}
	if got := m.View().Content; !strings.Contains(got, "outside the space's shared folders") || !strings.Contains(got, "Use follow with a file inside a shared folder.") {
		t.Fatal(got)
	}
	grants = append(grants, "/p")
	_, _ = m.Update(m.Init()())
	if !strings.Contains(m.View().Content, "Watching for it.") || probes != 1 {
		t.Fatal(m.View().Content, probes)
	}
	found = true
	_, cmd := m.Update(resolveTick{})
	_, check := m.Update(cmd())
	_, quit := m.Update(check())
	if quit == nil || m.target.Path != "/p/outside.md" || m.target.Root != "/p" {
		t.Fatal(m.target)
	}
}

func TestInitialResolutionReportsNoSharedFolders(t *testing.T) {
	search := &filelink.Search{
		Default: filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"},
		Grants:  func(context.Context) ([]string, error) { return nil, nil },
		Probe: func(context.Context, []filelink.Target) (map[filelink.Target]error, error) {
			t.Fatal("probed without a grant")
			return nil, nil
		},
	}
	m := &initialResolution{ctx: t.Context(), search: search, input: filelink.Input{Value: "report.md", Literal: true}}
	_, _ = m.Update(m.Init()())
	if got := m.View().Content; !strings.Contains(got, "No shared folders to search") {
		t.Fatal(got)
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'r'}))
	_, _ = m.Update(cmd())
	if got := m.View().Content; !strings.Contains(got, "No shared folders to search") {
		t.Fatal(got)
	}
	_, quit := m.Update(tea.KeyPressMsg(tea.Key{Code: 'q'}))
	if quit == nil || !m.cancelled {
		t.Fatal("did not quit unresolved view")
	}
}

func TestResolveInitialRefusesUncoveredParentOperand(t *testing.T) {
	search := &filelink.Search{
		Default: filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"},
		Grants:  func(context.Context) ([]string, error) { return []string{"/p"}, nil },
		Probe: func(context.Context, []filelink.Target) (map[filelink.Target]error, error) {
			t.Fatal("probed an ungranted file")
			return nil, nil
		},
	}
	target, selected, err := ResolveInitial(t.Context(), search, filelink.Input{Value: "../outside.md", Literal: true})
	if selected || target.Path != "" || !errors.Is(err, filelink.ErrSearchRootUnavailable) || err.Error() != "the file is outside the space's shared folders. Use follow with a file inside a shared folder." {
		t.Fatal(target, selected, err)
	}
}

func TestInitialResolutionRefreshesAfterGrantLoss(t *testing.T) {
	grants := []string{"/p", "/q"}
	search := &filelink.Search{
		Default: filelink.Context{Mode: "vm", Space: "dev", Root: "/p", Base: "/p"},
		Grants:  func(context.Context) ([]string, error) { return grants, nil },
		Probe: func(_ context.Context, targets []filelink.Target) (map[filelink.Target]error, error) {
			out := map[filelink.Target]error{}
			for _, target := range targets {
				switch target.Root {
				case "/p":
					out[target] = nil
				case "/q":
					return nil, filelink.ErrSearchRootUnavailable
				default:
					t.Fatal("unexpected target", target)
				}
			}
			return out, nil
		},
	}
	input := filelink.Input{Value: "report.md", Literal: true}
	result := search.FindInputs(t.Context(), []filelink.Input{input})[input]
	if len(result.Matches) != 0 || !errors.Is(result.Err, filelink.ErrSearchRootUnavailable) || errors.Is(result.Err, filelink.ErrSearchRootRefused) {
		t.Fatal(result)
	}
	m := &initialResolution{ctx: t.Context(), search: search, input: input, result: result}
	if got := m.View().Content; !strings.Contains(got, "File unavailable. Press r to search again.") || strings.Contains(got, "outside the space's shared folders") {
		t.Fatal(got)
	}
	if m.target.Path != "" {
		t.Fatal("partial hit selected", m.target)
	}
	grants = grants[:1]
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'r'}))
	_, check := m.Update(cmd())
	_, quit := m.Update(check())
	if quit == nil || m.target.Path != "/p/report.md" || m.target.Root != "/p" {
		t.Fatal(m.target)
	}
}
