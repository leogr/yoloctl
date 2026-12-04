package chatui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func (m *Model) diagramImagesEnabled() bool {
	return m.opts.Mermaid != nil && m.opts.DiagramControl != nil && m.opts.PreviewImage != nil &&
		m.previewCap.Supported && m.trueColor
}

func (m *Model) updateDiagramImages(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case PreviewReadyMsg:
		if markdownview.IsDiagramRequest(msg.Request) {
			id, cmd := m.diagramImages.Ready(msg.Request, msg.Generation, msg.Token,
				markdownview.DiagramImage{ID: msg.ID, Cols: msg.Cols, Rows: msg.Rows, Tile: msg.Tile})
			if id != "" {
				m.invalidateDiagramImages(id)
			}
			return cmd, true
		}
	case PreviewErrorMsg:
		if markdownview.IsDiagramRequest(msg.Request) {
			id, cmd := m.diagramImages.Fail(msg.Request, msg.Token)
			if id != "" {
				m.invalidateDiagramImages(id)
				if msg.Code != "evicted" && msg.Code != "hidden" && msg.Code != "stale" {
					m.say(levelWarn, "Mermaid image could not be drawn")
				}
			}
			return cmd, true
		}
	}
	return nil, false
}

func (m *Model) invalidateDiagramImages(id string) {
	m.holdReadingPosition()
	for key, body := range m.bodyCache {
		for _, diagram := range body.outcomes {
			if id == "" || diagram.Controls.ID == id {
				m.dropBody(key)
				break
			}
		}
	}
}

func (m *Model) syncDiagramImages() tea.Cmd {
	if m.opts.DiagramControl == nil {
		return nil
	}
	d := &m.diagramImages
	d.Send, d.Release = m.opts.DiagramControl, m.opts.ReleasePreview
	capability := m.previewCap
	changed, capCmd := d.Capability(m.diagramImagesEnabled(), capability.Generation, capability.MaxCols, capability.MaxRows, capability.Pixels)
	if changed {
		m.eachView(func() { m.invalidateDiagramImages("") })
	}
	if !d.Active() {
		return capCmd
	}
	draft, _, _ := m.layoutDraft()
	height := m.layoutTranscript(len(draft)).height
	visible := map[string]bool{}
	if !m.compact() && !m.source && m.overlay == nil && m.yourCall == nil && m.opts.Mermaid != nil {
		for _, row := range m.lastTranscript[min(m.scroll, len(m.lastTranscript)):min(m.scroll+height, len(m.lastTranscript))] {
			if ref, ok := m.fenceOf(row); ok {
				body := m.bodyCache[ref.key]
				visible[markdownview.DiagramID(ref.key, ref.occ, body.fences[ref.occ])] = true
			}
		}
	}
	ids, cmd := d.Reconcile(visible, markdownview.DiagramWidth(m.textWidth()), markdownview.DiagramImageRows(height), m.theme.Dark)
	for _, id := range ids {
		m.invalidateDiagramImages(id)
	}
	return tea.Batch(capCmd, cmd)
}
