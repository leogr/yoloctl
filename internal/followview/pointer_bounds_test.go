package followview

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/vmapi"
)

func TestFollowStoppedFooterIsNoClickTarget(t *testing.T) {
	var text strings.Builder
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&text, "[row%02d](https://example.org/%02d)  \n", i, i)
	}
	m, _ := fileModel(t, text.String(), Markdown)
	m.opts.Space = "dev"
	m.opts.Reader = VMReader{Path: m.opts.Path, Authority: func(context.Context) (VMAccess, error) { return VMAccess{}, vmapi.SpaceStoppedError("dev") }}
	applyWork(t, m, key(m, 'r', 0))
	if m.stopped == "" {
		t.Fatal("fixture is not stopped")
	}
	var opened string
	m.opts.OpenLink = func(s string) tea.Cmd { return func() tea.Msg { opened = s; return nil } }
	x, y := 1, m.bodyHeight()
	for {
		rowIndex := m.top + y
		if rowIndex < len(m.view.rows) {
			row := m.view.rows[rowIndex]
			if markdownview.ActionAt(m.method, row.Runs, x).Kind == markdownview.IntentURL {
				break
			}
		}
		if m.top == 0 {
			t.Fatal("fixture missing a document link below the footer")
		}
		key(m, tea.KeyUp, 0)
	}
	drawn := strings.Split(ansi.Strip(m.View().Content), "\n")[y]
	if strings.Contains(drawn, "row") {
		t.Fatalf("expected chrome at %d, saw %q", y, drawn)
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
	_, cmd := m.Update(tea.MouseReleaseMsg(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}))
	if cmd != nil {
		cmd()
	}
	if opened != "" {
		t.Errorf("clicked footer %q at y=%d and opened %s", drawn, y, opened)
	}
}

func TestFollowHoverSurvivesAnUnchangedPoll(t *testing.T) {
	m, _ := fileModel(t, "[example](https://example.org/test)", Markdown)
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}}
	m.Update(tea.MouseMotionMsg(tea.Mouse{X: 1, Y: 0}))
	before := m.hoverAction
	if before.Value != "https://example.org/test" {
		t.Fatalf("unexpected action before poll: %+v", before)
	}
	_, cmd := m.Update(pollMsg{})
	for _, work := range cmd().(tea.BatchMsg)[1:] {
		applyWork(t, m, work)
	}
	if m.hoverAction != before {
		t.Errorf("stationary hover after unchanged poll = %+v, was %+v", m.hoverAction, before)
	}
}

// Empty space below a short document is no target: a click there opens
// nothing (every row past the end used to map onto the last one).
func TestFollowClickBelowTheLastRowOpensNothing(t *testing.T) {
	m, _ := fileModel(t, "[web](https://example.org)", Markdown)
	opened := 0
	m.opts.OpenLink = func(string) tea.Cmd { return func() tea.Msg { opened++; return nil } }
	applyWork(t, m, m.work(false, true))
	m.mouse(tea.MouseMotionMsg(tea.Mouse{X: 1, Y: 6}))
	if m.hoverAction != (markdownview.Action{}) {
		t.Fatalf("hover below the document shows %+v", m.hoverAction)
	}
	m.mouse(tea.MouseClickMsg(tea.Mouse{X: 1, Y: 6, Button: tea.MouseLeft}))
	if cmd := m.mouse(tea.MouseReleaseMsg(tea.Mouse{X: 1, Y: 6, Button: tea.MouseLeft})); cmd != nil {
		cmd()
	}
	if opened != 0 {
		t.Fatalf("a click on empty row 6 of a one-row document opened the link %d time(s)", opened)
	}
}

// The refusal notice comes with a change of the refused rows, not with every
// refresh: an unchanged poll leaves a cleared or replaced notice alone.
func TestFollowRefusalNoticeOnlyWhenRefusedRowsChange(t *testing.T) {
	source := "|Name|Stage|Owner|Updated|Note|\n|---|---|---|---|---|\n"
	for i := 0; i < 12; i++ {
		source += fmt.Sprintf("|row-%02d-abcdefghijkl|abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ|abcdefghijklmnop|abcdefghijklmnop|%s|\n", i, strings.Repeat("long note words ", 4000))
	}
	m, _ := fileModel(t, source, Markdown)
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}}
	_, cmd := m.Update(tea.WindowSizeMsg{Width: 100, Height: 60})
	applyWork(t, m, cmd)
	applyWork(t, m, key(m, 'w', 0))
	if len(m.view.refused) == 0 || !strings.Contains(m.notice, "kept closed") {
		t.Fatalf("fixture needs a refusal: refused=%d notice=%q", len(m.view.refused), m.notice)
	}
	m.notice = "Copied 3 lines"
	_, cmd = m.Update(pollMsg{})
	for _, work := range cmd().(tea.BatchMsg)[1:] {
		applyWork(t, m, work)
	}
	if m.notice != "Copied 3 lines" {
		t.Fatalf("an unchanged poll replaced the notice with %q", m.notice)
	}
	applyWork(t, m, key(m, 'w', 0)) // collapse: nothing refused
	applyWork(t, m, key(m, 'w', 0)) // expand again: refused again, which is news
	if !strings.Contains(m.notice, "kept closed") {
		t.Fatalf("a new refusal shows no notice: %q", m.notice)
	}
}
