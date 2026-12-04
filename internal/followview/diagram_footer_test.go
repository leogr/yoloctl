package followview

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
)

func TestFollowDiagramControlKeepsOrdinaryFooter(t *testing.T) {
	m := mermaidModel(t, fence(1), &fakeRenderer{rows: 1})
	m.opts.PreviewImage = func(PictureRequest) tea.Cmd { return nil }
	m.opts.DiagramControl = func(chatimage.Frame) tea.Cmd { return nil }
	_, b := m.Update(tea.WindowSizeMsg{Width: 245, Height: 16})
	applyWork(t, m, b)
	_, cmd := m.Update(PictureCapabilityMsg{Supported: true, Generation: 1, MaxCols: 256, MaxRows: 256})
	applyWork(t, m, cmd)
	for i := 0; i < len(m.commandChips()); i++ {
		m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
		if m.chipFocus.Extra == "image" {
			break
		}
	}
	if m.chipFocus.Extra != "image" {
		t.Fatal("did not find Image")
	}
	rows := strings.Split(ansi.Strip(m.View().Content), "\n")
	t.Logf("Image focused, footer=%q", rows[len(rows)-1])
	if strings.Contains(rows[len(rows)-1], "not admitted") || strings.Contains(rows[len(rows)-1], "\x00") || strings.Contains(rows[len(rows)-1], m.chipFocus.Value) {
		t.Error("mislabelled Image action")
	}
}
