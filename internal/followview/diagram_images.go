package followview

import (
	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func (m *Model) syncDiagramImages() tea.Cmd {
	if m.opts.DiagramControl == nil || m.closed {
		return nil
	}
	d := &m.diagramImages
	d.Send, d.Release = m.opts.DiagramControl, m.opts.ReleasePreview
	changed, capCmd := d.Capability(m.opts.Mermaid != nil && m.pics.supported, m.pics.generation, m.pics.maxCols, m.pics.maxRows, m.pics.pixels)
	visible := map[string]bool{}
	if m.view != nil && !m.source && m.linkPrompt == nil {
		for _, row := range m.view.rows[min(m.top, len(m.view.rows)):min(m.top+m.bodyHeight(), len(m.view.rows))] {
			if row.Line < len(m.view.doc.Lines) {
				if id := m.view.doc.Lines[row.Line].DiagramID; id != "" {
					visible[id] = true
				}
			}
		}
	}
	ids, cmd := d.Reconcile(visible, markdownview.DiagramWidth(m.width), markdownview.DiagramImageRows(m.bodyHeight()), m.dark)
	var layout tea.Cmd
	if changed || len(ids) != 0 {
		layout = m.refreshDiagram()
	}
	return tea.Batch(capCmd, cmd, layout)
}
