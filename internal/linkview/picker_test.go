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
