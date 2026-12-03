package followview

// Faults in the pointer targets and the kept hint that the other tests do
// not notice (from archyFable's review of the test-round candidate).

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/vmapi"
)

// The hint kept across a refresh is the one under the same cell, not the
// first one of its row.
func TestFollowHoverTakenAgainFromTheSameCell(t *testing.T) {
	m, _ := fileModel(t, "[first](https://example.org/1) and [second](https://example.org/2)", Markdown)
	m.opts.Navigation = &filelink.Navigator{Context: filelink.Context{Mode: "host", Base: "/p", Root: "/p"}}
	x := -1
	for c := 0; c < 60; c++ {
		if markdownview.ActionAt(m.method, m.view.rows[0].Runs, c).Value == "https://example.org/2" {
			x = c
			break
		}
	}
	if x <= 0 {
		t.Fatalf("fixture: the second link is not on row 0 (x=%d)", x)
	}
	m.Update(tea.MouseMotionMsg(tea.Mouse{X: x, Y: 0}))
	before := m.hoverAction
	if before.Value != "https://example.org/2" {
		t.Fatalf("fixture: hover shows %+v", before)
	}
	_, cmd := m.Update(pollMsg{})
	for _, work := range cmd().(tea.BatchMsg)[1:] {
		applyWork(t, m, work)
	}
	t.Logf("RESULT pointer resting on the second link of a row (column %d): after a refresh the hint is for %q", x, m.hoverAction.Value)
	if m.hoverAction != before {
		t.Errorf("after a refresh the hint is %+v, was %+v", m.hoverAction, before)
	}
}

func zzStopped(t *testing.T) (*Model, *string) {
	var text strings.Builder
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&text, "[row%02d](https://example.org/%02d)  \n", i, i)
	}
	m, _ := fileModel(t, text.String(), Markdown)
	m.opts.Space = "dev"
	m.opts.Reader = VMReader{Path: m.opts.Path, Authority: func(context.Context) (VMAccess, error) { return VMAccess{}, vmapi.SpaceStoppedError("dev") }}
	applyWork(t, m, key(m, 'r', 0))
	if m.stopped == "" || m.bodyHeight() >= m.height-1 {
		t.Fatalf("fixture: not stopped, or the start command takes no row (body %d of %d)", m.bodyHeight(), m.height)
	}
	opened := new(string)
	m.opts.OpenLink = func(s string) tea.Cmd { return func() tea.Msg { *opened = s; return nil } }
	return m, opened
}

// A press on the start-command rows starts no gesture.
func TestFollowPressOnTheStoppedFooterStartsNothing(t *testing.T) {
	m, _ := zzStopped(t)
	y := m.bodyHeight()
	m.Update(tea.MouseClickMsg(tea.Mouse{X: 1, Y: y, Button: tea.MouseLeft}))
	t.Logf("RESULT press on the first start-command row (y=%d, body is %d rows): gesture started %v, selection %v", y, m.bodyHeight(), m.drag, m.selection != nil)
	if m.drag || m.selection != nil {
		t.Errorf("a press on the footer started a gesture: drag %v, selection %+v", m.drag, m.selection)
	}
}

// A press on the last drawn row's link and a release on the footer under it
// is no click on that link.
func TestFollowReleaseOnTheStoppedFooterIsNoClick(t *testing.T) {
	m, opened := zzStopped(t)
	last := m.bodyHeight() - 1
	for markdownview.ActionAt(m.method, m.view.rows[m.top+last].Runs, 1).Kind != markdownview.IntentURL {
		if m.top == 0 {
			t.Fatalf("fixture: no scroll position puts a link on the last drawn row %d", last)
		}
		key(m, tea.KeyUp, 0)
	}
	m.Update(tea.MouseClickMsg(tea.Mouse{X: 1, Y: last, Button: tea.MouseLeft}))
	_, cmd := m.Update(tea.MouseReleaseMsg(tea.Mouse{X: 1, Y: last + 1, Button: tea.MouseLeft}))
	if cmd != nil {
		cmd()
	}
	t.Logf("RESULT press on the link of the last drawn row, release one row lower on the footer: opened %q", *opened)
	if *opened != "" {
		t.Errorf("the release on the footer opened %s", *opened)
	}
}
