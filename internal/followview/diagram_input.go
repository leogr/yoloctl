package followview

import (
	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/markdownview"
)

func (m *Model) refreshDiagram() tea.Cmd {
	m.captureAnchor()
	m.clearSelection()
	m.gen++
	return m.work(false, true)
}

func (m *Model) diagramAction(action markdownview.Action) tea.Cmd {
	position, ok := m.diagramPosition[action.Value]
	if !ok {
		return nil
	}
	var cmd tea.Cmd
	switch action.Extra {
	case "image":
		position.Source = false
		m.diagramPan = markdownview.DiagramPan{ID: action.Value}
		cmd = m.diagramImages.Open(action.Value, m.view.drawn.sources[action.Value], markdownview.DiagramWidth(m.width),
			markdownview.DiagramImageRows(m.bodyHeight()), m.dark)
	case "zoom-in", "zoom-out", "fit", "actual":
		m.diagramPan = markdownview.DiagramPan{ID: action.Value}
		return m.diagramImages.Zoom(action.Value, action.Extra, .5, .5)
	case "pan":
		if m.diagramPan.ID == action.Value {
			m.diagramPan = markdownview.DiagramPan{}
		} else {
			m.diagramPan = markdownview.DiagramPan{ID: action.Value}
		}
	case "source", "text":
		cmd = m.diagramImages.Close(action.Value)
		position.Source = action.Extra == "source"
		m.diagramPan = markdownview.DiagramPan{ID: action.Value}
	}
	m.diagramPosition[action.Value] = position
	return tea.Batch(cmd, m.refreshDiagram())
}

func (m *Model) panDiagram(dx, dy int) tea.Cmd {
	if dx == 0 && dy == 0 {
		return nil
	}
	id := m.diagramPan.ID
	position, ok := m.diagramPosition[id]
	if !ok || position.Source {
		return nil
	}
	if m.diagramImages.HasTile(id) {
		return m.diagramImages.Pan(id, dx, dy)
	}
	position.Column += dx
	position.Row += dy
	m.diagramPosition[id] = position
	return m.refreshDiagram()
}

func (m *Model) diagramKey(key tea.KeyPressMsg) (tea.Cmd, bool) {
	id := m.diagramPan.ID
	position, ok := m.diagramPosition[id]
	if id == "" || !ok || m.pasting || m.source {
		return nil, false
	}
	stroke := key.Keystroke()
	if stroke == "esc" {
		m.diagramPan = markdownview.DiagramPan{}
		return m.refreshDiagram(), true
	}
	if stroke == "s" && !key.IsRepeat {
		mode := "source"
		if position.Source {
			mode = "text"
		}
		return m.diagramAction(markdownview.Action{Kind: markdownview.IntentDiagram, Value: id, Extra: mode}), true
	}
	if zoom := markdownview.DiagramZoomKey(stroke); zoom != "" && m.diagramImages.HasTile(id) {
		return m.diagramImages.Zoom(id, zoom, .5, .5), true
	}
	if dx, dy, ok := markdownview.DiagramNudge(stroke); ok && !position.Source {
		return m.panDiagram(dx, dy), true
	}
	return nil, false
}

func (m *Model) diagramMouse(msg tea.MouseMsg) (tea.Cmd, bool) {
	if m.diagramPan.ID == "" || m.view == nil || m.source {
		return nil, false
	}
	var id string
	var canvas bool
	mo := msg.Mouse()
	r := m.top + mo.Y
	if mo.Y >= 0 && mo.Y < m.bodyHeight() && r < len(m.view.rows) &&
		(m.detailRows == 0 || mo.Y < m.detailTop || mo.Y >= m.detailTop+m.detailRows) {
		row := m.view.rows[r]
		if row.Line < len(m.view.doc.Lines) && mo.X >= 0 && mo.X < markdownview.RunsWidth(m.method, row.Runs) {
			line := m.view.doc.Lines[row.Line]
			id, canvas = line.DiagramID, line.Diagram > 0
			if canvas && id == m.diagramPan.ID && line.DiagramTileRow > 0 {
				if cmd, ok := m.diagramImages.ZoomWheel(msg, id, mo.X-markdownview.CardPad(m.width), line.DiagramTileRow-1); ok {
					return cmd, true
				}
			}
		}
	}
	dx, dy, handled := m.diagramPan.Mouse(msg, id, canvas)
	// Pan focus is painted in View. An outside press can go straight to
	// the normal mouse handler without changing its layout or generation.
	if handled {
		return m.panDiagram(dx, dy), true
	}
	return nil, false
}
