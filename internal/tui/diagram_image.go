package tui

import (
	"context"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/mermaid"
	"github.com/leogr/yoloctl/internal/tui/term"
)

func (m *model) cancelDiagramImage(s *term.Session, request uint64) {
	b := &m.images
	if request < b.diagramRequests[s] {
		return
	}
	if b.diagramRequests == nil {
		b.diagramRequests = make(map[*term.Session]uint64)
	}
	b.diagramRequests[s] = request
	b.diagramRefits = slices.DeleteFunc(b.diagramRefits, func(refit imageMsg) bool { return refit.session == s })
	if job := b.job; job != nil && job.msg.session == s && job.msg.frame.Op == chatimage.OpDiagram && job.msg.frame.Request <= request {
		job.cancel()
		b.job = nil
	}
}

func (m *model) answerDiagram(msg imageMsg) {
	b := &m.images
	s, f := msg.session, msg.frame
	if f.Request <= b.diagramRequests[s] || f.Generation != b.advertised.generation {
		m.rejectDiagram(msg, "stale")
		return
	}
	m.cancelDiagramImage(s, f.Request)
	if code := m.diagramRequestError(msg); code != "" {
		m.rejectDiagram(msg, code)
		return
	}
	if b.job != nil || len(b.diagramRefits) > 0 {
		if f.Token == "" {
			m.rejectDiagram(msg, "busy")
		} else {
			b.diagramRefits = append(b.diagramRefits, msg)
		}
		return
	}
	m.startDiagram(msg)
}

func (m *model) diagramRequestError(msg imageMsg) string {
	s, f := msg.session, msg.frame
	switch {
	case f.Generation != m.images.advertised.generation:
		return "stale"
	case !m.imagesSupported() || !m.images.advertised.supported:
		return "unsupported"
	case !m.paneShown(s):
		return "hidden"
	case f.Token != "" && !slices.ContainsFunc(m.imageRegistry.Active(s), func(p chatimage.Placement) bool {
		return p.Token == f.Token && p.SourceHash == f.Diagram.Hash
	}):
		return "stale"
	}
	return ""
}

func (m *model) rejectDiagram(msg imageMsg, code string) {
	m.sendImage(msg.session, chatimage.Frame{Op: chatimage.OpError, Generation: m.images.advertised.generation,
		Request: msg.frame.Request, Code: code})
}

// syncDiagramRefits keeps visible refits in arrival order while the worker is
// busy, and rechecks the placement before starting the next one.
func (m *model) syncDiagramRefits(live map[*term.Session]bool) {
	b := &m.images
	b.diagramRefits = slices.DeleteFunc(b.diagramRefits, func(msg imageMsg) bool {
		if !live[msg.session] {
			return true
		}
		if code := m.diagramRequestError(msg); code != "" {
			m.rejectDiagram(msg, code)
			return true
		}
		return false
	})
	if b.job == nil && len(b.diagramRefits) != 0 {
		next := b.diagramRefits[0]
		b.diagramRefits = slices.Delete(b.diagramRefits, 0, 1)
		m.startDiagram(next)
	}
}

func (m *model) startDiagram(msg imageMsg) {
	b := &m.images
	ctx, cancel := context.WithTimeout(context.Background(), hostFailSafe)
	job := &imageJob{msg: msg, generation: b.advertised.generation, cellW: m.hostGeometry.width, cellH: m.hostGeometry.height, cancel: cancel}
	b.job = job
	prepare := b.prepareDiagram
	if prepare == nil {
		prepare = mermaid.Default().PrepareDiagram
	}
	go func() {
		defer cancel()
		prepared, err := prepare(ctx, msg.frame, job.cellW, job.cellH)
		b.mu.Lock()
		job.prepared, job.err, job.done = prepared, err, true
		b.mu.Unlock()
		m.wake()
	}()
}

func (m *model) showDiagram(s *term.Session, f chatimage.Frame, generation uint64, prepared chatimage.Prepared) tea.Cmd {
	chip := chatimage.DiagramChip(f.Diagram.Text)
	if f.Token == "" {
		f.Chip = chip
		return m.showPrepared(s, f, generation, prepared)
	}
	id, ok := m.nextImageID()
	if !ok {
		m.sendImage(s, chatimage.Frame{Op: chatimage.OpError, Generation: generation, Request: f.Request, Code: "failed"})
		return nil
	}
	next := chatimage.Placement{ID: id, Rows: prepared.Rows, Cols: prepared.Cols, Request: f.Request, Generation: generation}
	old, ok := m.imageRegistry.ReplaceDiagram(s, f.Token, f.Diagram.Hash, next, chip)
	if !ok {
		m.sendImage(s, chatimage.Frame{Op: chatimage.OpError, Generation: generation, Request: f.Request, Code: "stale"})
		return nil
	}
	ready := imageReadyMsg{session: s, frame: chatimage.Frame{Op: chatimage.OpReady, Generation: generation, Request: f.Request,
		Token: old.Token, ID: id, Order: old.Order, Cols: next.Cols, Rows: next.Rows, Format: prepared.Format, Tile: prepared.Tile}}
	return tea.Sequence(tea.Raw(chatimage.TransmitSequence(id, prepared)+chatimage.DeleteSequence(old.ID)), func() tea.Msg { return ready })
}

// newDiagramPlacement records the source revision on a diagram's new tile.
func newDiagramPlacement(p chatimage.Placement, f chatimage.Frame) chatimage.Placement {
	if f.Diagram != nil {
		p.SourceHash = f.Diagram.Hash
	}
	return p
}

// A new measurement supersedes any raster in flight. Existing placement
// tokens stay live while the pane requests replacement crops.
func (m *model) diagramCellSizeChanged() {
	b := &m.images
	clear(b.told) // advertise the new geometry without changing image capability
	b.diagramRefits = nil
	b.mu.Lock()
	b.refitInbox = nil
	b.mu.Unlock()
	if job := b.job; job != nil && job.msg.frame.Op == chatimage.OpDiagram {
		job.cancel()
		b.job = nil
	}
}
