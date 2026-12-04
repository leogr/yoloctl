package chatui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/markdownview"
)

func (m *Model) diagramAction(ref fenceRef, act action) tea.Cmd {
	s := &m.diagrams
	card, ok := s.cards[ref]
	if !ok || card.id != act.Value {
		return nil
	}
	m.drag = dragState{}
	m.holdReadingPosition()
	if s.pan.ID != "" && s.panFence != ref {
		m.dropBody(s.panFence.key)
	}
	var cmd tea.Cmd
	switch act.Extra {
	case "image":
		body := m.bodyCache[ref.key]
		if ref.occ >= len(body.fences) {
			return nil
		}
		card.position.Source = false
		s.pan = markdownview.DiagramPan{ID: card.id}
		draft, _, _ := m.layoutDraft()
		height := m.layoutTranscript(len(draft)).height
		cmd = m.diagramImages.Open(card.id, body.fences[ref.occ], markdownview.DiagramWidth(m.textWidth()),
			markdownview.DiagramImageRows(height), m.theme.Dark)
	case "zoom-in", "zoom-out", "fit", "actual":
		s.panFence = ref
		s.pan = markdownview.DiagramPan{ID: card.id}
		return m.diagramImages.Zoom(card.id, act.Extra, .5, .5)
	case "pan":
		if s.pan.ID == card.id {
			s.pan = markdownview.DiagramPan{}
		} else {
			s.pan = markdownview.DiagramPan{ID: card.id}
		}
	case "source", "text":
		cmd = m.diagramImages.Close(card.id)
		card.position.Source = act.Extra == "source"
		s.pan = markdownview.DiagramPan{ID: card.id}
	}
	s.panFence = ref
	s.cards[ref] = card
	m.dropBody(ref.key)
	return cmd
}

func (m *Model) panDiagram(dx, dy int) tea.Cmd {
	if dx == 0 && dy == 0 {
		return nil
	}
	s := &m.diagrams
	card, ok := s.cards[s.panFence]
	if !ok || card.id != s.pan.ID || card.position.Source {
		return nil
	}
	if m.diagramImages.HasTile(card.id) {
		return m.diagramImages.Pan(card.id, dx, dy)
	}
	card.position.Column += dx
	card.position.Row += dy
	s.cards[s.panFence] = card
	m.holdReadingPosition()
	m.dropBody(s.panFence.key)
	return nil
}

func (m *Model) diagramMouse(msg tea.MouseMsg) (tea.Cmd, bool) {
	s := &m.diagrams
	if s.pan.ID == "" {
		return nil, false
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
			line := body.lines[row.line]
			canvas = line.DiagramID == id && line.Diagram > 0
			if canvas && id == s.pan.ID && line.DiagramTileRow > 0 {
				x := col - bodyIndent - markdownview.CardPad(body.drawWidth)
				if cmd, ok := m.diagramImages.ZoomWheel(msg, id, x, line.DiagramTileRow-1); ok {
					return cmd, true
				}
			}
		}
	}
	before := s.pan.ID
	dx, dy, handled := s.pan.Mouse(msg, id, canvas)
	if before != s.pan.ID {
		m.holdReadingPosition()
		m.dropBody(s.panFence.key)
	}
	if handled {
		return m.panDiagram(dx, dy), true
	}
	return nil, false
}

func (m *Model) diagramKey(key tea.KeyPressMsg) (tea.Cmd, bool) {
	if m.source || m.yourCall != nil || m.focus == focusPanel || m.pasting {
		return nil, false
	}
	s := &m.diagrams
	stroke := key.Keystroke()
	if s.pan.ID == "" && stroke != "alt+d" {
		return nil, false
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
			if nextControl.Range == "" && !nextControl.Image && nextControl.OfferImage && !nextControl.Source {
				mode = "image"
			}
			return m.diagramAction(next, action{Kind: markdownview.IntentDiagram, Value: nextControl.ID, Extra: mode}), true
		}
	}
	if s.pan.ID == "" {
		return nil, false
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
		return nil, visible && stroke == "esc"
	}
	if stroke == "s" && !key.IsRepeat {
		mode := "source"
		if card.position.Source {
			mode = "text"
		}
		return m.diagramAction(s.panFence, action{Kind: markdownview.IntentDiagram, Value: card.id, Extra: mode}), true
	}
	if zoom := markdownview.DiagramZoomKey(stroke); zoom != "" && m.diagramImages.HasTile(card.id) {
		return m.diagramImages.Zoom(card.id, zoom, .5, .5), true
	}
	if stroke == "i" && !key.IsRepeat && m.diagramImagesEnabled() {
		mode := "image"
		if m.diagramImages.HasTile(card.id) {
			mode = "text"
		}
		return m.diagramAction(s.panFence, action{Kind: markdownview.IntentDiagram, Value: card.id, Extra: mode}), true
	}
	if dx, dy, ok := markdownview.DiagramNudge(stroke); ok && !card.position.Source {
		return m.panDiagram(dx, dy), true
	}
	return nil, false
}
