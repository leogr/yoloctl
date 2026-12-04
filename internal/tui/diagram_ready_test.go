package tui

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/tui/term"
)

func TestDiagramReadyChecksPaneVisibilityAgain(t *testing.T) {
	for _, hide := range []bool{false, true} {
		m, s := supportedBroker(t, nil)
		var response chatimage.Frame
		m.images.queue = func(_ *term.Session, f chatimage.Frame) bool {
			if f.Op == chatimage.OpReady || f.Op == chatimage.OpError {
				response = f
			}
			return true
		}
		const request = uint64(1)<<63 | 1
		f := chatimage.DiagramFrame(1, request, 10, 5, "", "flowchart LR\n A-->B", chatimage.DiagramView{})
		tile, err := chatimage.Prepare(smallPNG(t), 10, 20, 10, 5)
		if err != nil {
			t.Fatal(err)
		}
		tile.Tile = &chatimage.DiagramTile{Width: tile.Cols * 10, Height: tile.Rows * 20, View: chatimage.DiagramView{Scale: 1}}
		job := &imageJob{msg: imageMsg{session: s, frame: f}, generation: 1, cellW: 10, cellH: 20, cancel: func() {}, prepared: tile, done: true}
		m.images.job = job
		announce := m.finishImageJob(map[*term.Session]bool{s: true})
		if announce == nil {
			t.Fatal("missing transmit")
		}
		seq := reflect.ValueOf(announce())
		if seq.Kind() != reflect.Slice || seq.Len() != 2 {
			t.Fatal("expected transmission followed by notification")
		}
		if sent := rawOutput(seq.Index(0).Interface().(tea.Cmd)); sent == "" {
			t.Fatal("no transmit sequence")
		}
		ready := seq.Index(1).Interface().(tea.Cmd)()
		if hide {
			other, err := term.Start(term.Options{Rows: m.viewRows(), Cols: m.width, Argv: []string{"sleep", "30"}})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(other.Close)
			m.tabs.Add(testTab(other, "shell", false))
			if m.paneShown(s) {
				t.Fatal("new tab should hide diagram pane")
			}
			rawOutput(m.syncImages(), m)
		}
		_, cleanup := m.Update(ready)
		active := len(m.imageRegistry.Active(s))
		if hide && (response.Code != "hidden" || active != 0 || !strings.Contains(rawOutput(cleanup), chatimage.DeleteSequence(ready.(imageReadyMsg).frame.ID))) {
			t.Fatal("hidden diagram did not retire the transmitted placement")
		}
		t.Logf("tab visible=%v host reply=%s active placements=%d", m.paneShown(s), response.Op, len(m.imageRegistry.Active(s)))
		if hide && response.Op == chatimage.OpReady || !hide && response.Op != chatimage.OpReady {
			t.Error("wrong late diagram disposition")
		}
	}
}
