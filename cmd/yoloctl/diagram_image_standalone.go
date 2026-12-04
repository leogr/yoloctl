package main

import (
	"context"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/mermaid"
)

type standaloneDiagramMsg chatimage.Frame

func standaloneDiagramControl(frame chatimage.Frame) tea.Cmd {
	return func() tea.Msg { return standaloneDiagramMsg(frame) }
}

func (img *standaloneImages) diagram(f chatimage.Frame) tea.Cmd {
	req := chatui.PreviewRequest{Generation: f.Generation, Request: f.Request}
	if f.Op == chatimage.OpDiagram && img.supported() && f.Generation < img.generation {
		return nil // the measurement's capability notice schedules the replacement
	}
	if f.Request < img.diagramRequest || f.Op == chatimage.OpDiagram && f.Request == img.diagramRequest {
		return previewError(req, "stale")
	}
	img.diagramRequest = f.Request
	img.diagramRefit = chatimage.Frame{}
	if img.job != nil && img.job.frame.Op == chatimage.OpDiagram {
		img.job.cancel()
		img.job = nil
	}
	if f.Op == chatimage.OpDiagramCancel {
		return nil
	}
	if f.Op != chatimage.OpDiagram || f.Validate() != nil {
		return previewError(req, "failed")
	}
	return img.scheduleDiagram(f)
}

func (img *standaloneImages) scheduleDiagram(f chatimage.Frame) tea.Cmd {
	req := chatui.PreviewRequest{Generation: f.Generation, Request: f.Request}
	if !img.supported() || f.Generation != img.generation {
		return previewError(req, "stale")
	}
	if f.Token != "" && !slices.ContainsFunc(img.active, func(p chatimage.Placement) bool {
		return p.Token == f.Token && p.SourceHash == f.Diagram.Hash
	}) {
		return previewError(req, "stale")
	}
	if img.job != nil {
		if f.Token == "" {
			return previewError(req, "busy")
		}
		img.diagramRefit = f
		return nil
	}
	ctx, cancel := context.WithTimeout(img.ctx, chatViewRequestTimeout)
	job := &standaloneJob{req: req, frame: f, generation: img.generation, cellW: img.cellW, cellH: img.cellH, cancel: cancel}
	img.job = job
	send := img.send
	prepare := img.prepareDiagram
	if prepare == nil {
		prepare = mermaid.Default().PrepareDiagram
	}
	go func() {
		defer cancel()
		job.prepared, job.err = prepare(ctx, f, job.cellW, job.cellH)
		if send != nil {
			send(standaloneJobDone{job: job})
		}
	}()
	return nil
}

// startDiagramRefit gives the latest waiting refit the slot after a preview
// finishes. scheduleDiagram checks that its placement is still active.
func (img *standaloneImages) startDiagramRefit() tea.Cmd {
	if img.job != nil || img.diagramRefit.Op == "" {
		return nil
	}
	f := img.diagramRefit
	img.diagramRefit = chatimage.Frame{}
	return img.scheduleDiagram(f)
}

func (img *standaloneImages) showDiagram(f chatimage.Frame, p chatimage.Prepared) tea.Cmd {
	req := chatui.PreviewRequest{Generation: f.Generation, Request: f.Request}
	if f.Token == "" {
		return img.place(req, p, f.Diagram.Hash)
	}
	id, ok := img.ids.Next()
	if !ok {
		return previewError(req, "failed")
	}
	next := chatimage.Placement{ID: id, Cols: p.Cols, Rows: p.Rows, Request: f.Request, Generation: f.Generation}
	active, old, ok := chatimage.ReplaceDiagram(img.active, f.Token, f.Diagram.Hash, next)
	if !ok {
		return previewError(req, "stale")
	}
	img.active = active
	ready := chatui.PreviewReadyMsg{Request: f.Request, Generation: img.generation, Token: old.Token, ID: id, Order: old.Order,
		Cols: p.Cols, Rows: p.Rows, Format: p.Format, Tile: p.Tile}
	return tea.Sequence(
		tea.Raw(chatimage.TransmitSequence(id, p)+chatimage.DeleteSequence(old.ID)),
		func() tea.Msg { return ready },
	)
}
