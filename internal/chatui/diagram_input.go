package chatui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/markdownview"
)

func (m *Model) diagramAction(ref fenceRef, act action) {
	s := &m.diagrams
	card, ok := s.cards[ref]
	if !ok || card.id != act.Value {
		return
	}
	m.drag = dragState{}
	m.holdReadingPosition()
	if s.pan.ID != "" && s.panFence != ref {
		m.dropBody(s.panFence.key)
	}
	switch act.Extra {
	case "pan":
		if s.pan.ID == card.id {
			s.pan = markdownview.DiagramPan{}
		} else {
			s.pan = markdownview.DiagramPan{ID: card.id}
		}
	case "source", "text":
		card.position.Source = act.Extra == "source"
		s.pan = markdownview.DiagramPan{ID: card.id}
	}
	s.panFence = ref
	s.cards[ref] = card
	m.dropBody(ref.key)
}

func (m *Model) panDiagram(dx, dy int) {
	if dx == 0 && dy == 0 {
		return
	}
	s := &m.diagrams
	card, ok := s.cards[s.panFence]
	if !ok || card.id != s.pan.ID || card.position.Source {
		return
	}
	card.position.Column += dx
	card.position.Row += dy
	s.cards[s.panFence] = card
	m.holdReadingPosition()
	m.dropBody(s.panFence.key)
}

func (m *Model) diagramMouse(msg tea.MouseMsg) bool {
	s := &m.diagrams
	if s.pan.ID == "" {
		return false
	}
	mo := msg.Mouse()
	var id string
	var canvas bool
	if m.inTranscript(mo.X, mo.Y) {
		row, ok := m.rowAt(mo.Y)
		col := m.transcriptCol(mo.X)
		if ref, found := m.fenceOf(row); ok && found && col >= bodyIndent && col < runsWidth(m.widthMethod, row.runs) {
			body := m.bodyCache[row.key]
			id = body.outcomes[ref.occ].Controls.ID
			canvas = body.lines[row.line].DiagramID == id && body.lines[row.line].Diagram > 0
		}
	}
	before := s.pan.ID
	dx, dy, handled := s.pan.Mouse(msg, id, canvas)
	if before != s.pan.ID {
		m.holdReadingPosition()
		m.dropBody(s.panFence.key)
	}
	if handled {
		m.panDiagram(dx, dy)
	}
	return handled
}

func (m *Model) diagramKey(key tea.KeyPressMsg) bool {
	if m.source || m.yourCall != nil || m.focus == focusPanel || m.pasting {
		return false
	}
	s := &m.diagrams
	stroke := key.Keystroke()
	if s.pan.ID == "" && stroke != "alt+d" {
		return false
	}
	rows := m.lastTranscript[min(m.scroll, len(m.lastTranscript)):min(m.scroll+m.lastBodyHeight, len(m.lastTranscript))]
	if stroke == "alt+d" && !key.IsRepeat {
		var first, next fenceRef
		var firstControl, nextControl markdownview.DiagramControls
		afterFocus := s.pan.ID == ""
		for _, row := range rows {
			ref, ok := m.fenceOf(row)
			if !ok {
				continue
			}
			controls := m.bodyCache[ref.key].outcomes[ref.occ].Controls
			if controls.ID == "" {
				continue
			}
			if firstControl.ID == "" {
				first, firstControl = ref, controls
			}
			if controls.ID == s.pan.ID {
				afterFocus = true
			} else if afterFocus {
				next, nextControl = ref, controls
				break
			}
		}
		if nextControl.ID == "" {
			next, nextControl = first, firstControl
		}
		if nextControl.ID != "" {
			mode := "pan"
			if nextControl.Source {
				mode = "text"
			}
			m.diagramAction(next, action{Kind: markdownview.IntentDiagram, Value: nextControl.ID, Extra: mode})
			return true
		}
	}
	if s.pan.ID == "" {
		return false
	}
	card := s.cards[s.panFence]
	visible := false
	for _, row := range rows {
		if ref, ok := m.fenceOf(row); ok && ref == s.panFence && m.bodyCache[ref.key].outcomes[ref.occ].Controls.ID == s.pan.ID {
			visible = true
			break
		}
	}
	if !visible || card.id != s.pan.ID || stroke == "esc" {
		s.pan = markdownview.DiagramPan{}
		m.holdReadingPosition()
		m.dropBody(s.panFence.key)
		return visible && stroke == "esc"
	}
	if stroke == "s" && !key.IsRepeat {
		mode := "source"
		if card.position.Source {
			mode = "text"
		}
		m.diagramAction(s.panFence, action{Kind: markdownview.IntentDiagram, Value: card.id, Extra: mode})
		return true
	}
	if dx, dy, ok := markdownview.DiagramNudge(stroke); ok && !card.position.Source {
		m.panDiagram(dx, dy)
		return true
	}
	return false
}
