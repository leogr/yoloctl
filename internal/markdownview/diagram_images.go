package markdownview

import (
	"maps"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/chatimage"
)

const diagramRequestBit = uint64(1) << 63

// IsDiagramRequest distinguishes diagram replies from the ordinary preview
// request sequence of the same pane.
func IsDiagramRequest(id uint64) bool { return id&diagramRequestBit != 0 }

type DiagramImage struct {
	ID         uint32
	Cols, Rows int
	Tile       *chatimage.DiagramTile
}

type diagramImageState struct {
	DiagramImage
	source, token string
	request       uint64 // latest unanswered request
	view          chatimage.DiagramView
	cols, rows    int
	fitted        bool
	pixels        chatimage.CellPixels
}

// DiagramImages owns local mode, crop and the host's placement tokens for a
// pane. Render workers receive snapshots, never this mutable state.
type DiagramImages struct {
	supported        bool
	generation       uint64
	maxCols, maxRows int
	pixels           chatimage.CellPixels
	sequence         uint64
	pending          string
	images           map[string]diagramImageState
	Send             func(chatimage.Frame) tea.Cmd
	Release          func(string) tea.Cmd
}

type DiagramImageSnapshot struct {
	supported bool
	images    map[string]diagramImageState
}

func (d *DiagramImages) Snapshot() DiagramImageSnapshot {
	return DiagramImageSnapshot{d.supported && d.Send != nil, maps.Clone(d.images)}
}

func (d *DiagramImages) Present(id string, diagram Diagram, cols, rows int, dark bool) Diagram {
	return (DiagramImageSnapshot{d.supported && d.Send != nil, d.images}).Present(id, diagram, cols, rows, dark)
}

func (s DiagramImageSnapshot) HasTile(id string) bool { return s.images[id].Tile != nil }

// Present keeps the last tile clipped to the available area while it refits.
// Text offsets remain in the view.
func (s DiagramImageSnapshot) Present(id string, diagram Diagram, cols, rows int, dark bool) Diagram {
	if !s.supported {
		return diagram
	}
	diagram.Controls.ID, diagram.Controls.OfferImage = id, true
	state := s.images[id]
	if diagram.Controls.Source || state.Tile == nil || cols <= 0 || rows <= 0 || state.Tile.View.Dark != dark {
		return diagram
	}
	diagram.Controls.OfferImage = false
	diagram.Controls.Image = true
	diagram.Controls.Range = ""
	diagram.Image = state.DiagramImage
	diagram.Lines = make([]string, min(rows, state.Rows))
	for row := range diagram.Lines {
		diagram.Lines[row] = chatimage.PlaceholderRow(row, min(cols, state.Cols))
	}
	diagram.Clipped = true // only the two fence boundaries prove an exact Quote
	diagram.Pending = false
	return diagram
}

// Capability keeps diagram placements across changes to measured cells.
// A host generation change without a new measurement, or loss of support,
// still releases them.
func (d *DiagramImages) Capability(supported bool, generation uint64, cols, rows int, pixels chatimage.CellPixels) (bool, tea.Cmd) {
	supported = supported && d.Send != nil
	remeasured := supported && d.supported && pixels.Known() && d.pixels.Known() && pixels != d.pixels
	changed := d.supported != supported || d.generation != generation
	d.supported, d.generation, d.maxCols, d.maxRows, d.pixels = supported, generation, cols, rows, pixels
	if !changed || remeasured {
		return false, nil
	}
	var commands []tea.Cmd
	for _, id := range slices.Sorted(maps.Keys(d.images)) {
		commands = append(commands, d.Close(id))
	}
	return true, tea.Batch(commands...)
}

func (d *DiagramImages) Open(id, source string, cols, rows int, dark bool) tea.Cmd {
	entry := d.images[id]
	if entry.source == "" {
		entry.source = source
	}
	entry.view = chatimage.DiagramView{Dark: dark}
	entry.fitted = true
	return d.ask(id, entry, cols, rows)
}

func (d *DiagramImages) ask(id string, entry diagramImageState, cols, rows int) tea.Cmd {
	cols, rows = min(cols, d.maxCols), min(rows, d.maxRows)
	if !d.supported || d.Send == nil || cols < 1 || rows < 1 || entry.source == "" {
		return nil
	}
	if d.images == nil {
		d.images = map[string]diagramImageState{}
	}
	if d.pending != "" && d.pending != id {
		if previous := d.images[d.pending]; previous.token == "" {
			delete(d.images, d.pending)
		}
	}
	d.sequence++
	entry.request, entry.cols, entry.rows, entry.pixels = diagramRequestBit|d.sequence, cols, rows, d.pixels
	d.images[id], d.pending = entry, id
	return d.Send(chatimage.DiagramFrame(d.generation, entry.request, cols, rows, entry.token, entry.source, entry.view))
}

func (d *DiagramImages) Active() bool { return len(d.images) != 0 }

func (d *DiagramImages) HasTile(id string) bool { return d.images[id].Tile != nil }

func (d *DiagramImages) Pan(id string, dx, dy int) tea.Cmd {
	entry := d.images[id]
	if entry.Tile == nil || entry.fitted || dx == 0 && dy == 0 {
		return nil
	}
	if entry.view.Scale == 0 {
		entry.view = entry.Tile.View
	}
	entry.view.X += float64(dx) * float64(entry.Tile.Width) / float64(entry.Cols) / entry.view.Scale
	entry.view.Y += float64(dy) * float64(entry.Tile.Height) / float64(entry.Rows) / entry.view.Scale
	return d.ask(id, entry, entry.cols, entry.rows)
}

// Zoom anchors the point at the given fractions of the viewport, or its
// center for the keyboard and control buttons.
func (d *DiagramImages) Zoom(id, action string, x, y float64) tea.Cmd {
	entry := d.images[id]
	if entry.Tile == nil {
		return nil
	}
	if action == "fit" {
		entry.view = chatimage.DiagramView{Dark: entry.view.Dark}
		entry.fitted = true
		return d.ask(id, entry, entry.cols, entry.rows)
	}
	if entry.view.Scale == 0 {
		entry.view = entry.Tile.View
	}
	before := entry.view.Scale
	switch action {
	case "zoom-in":
		entry.view.Scale *= 1.25
	case "zoom-out":
		entry.view.Scale /= 1.25
	case "actual":
		entry.view.Scale = 1
	default:
		return nil
	}
	entry.fitted = false
	offset := 1/before - 1/entry.view.Scale
	entry.view.X += x * float64(entry.Tile.Width) * offset
	entry.view.Y += y * float64(entry.Tile.Height) * offset
	return d.ask(id, entry, entry.cols, entry.rows)
}

func DiagramZoomKey(key string) string {
	switch key {
	case "+", "=":
		return "zoom-in"
	case "-":
		return "zoom-out"
	case "0":
		return "fit"
	case "1":
		return "actual"
	}
	return ""
}

// ZoomWheel reports Ctrl-wheel over a graphics tile as pointer-relative zoom.
func (d *DiagramImages) ZoomWheel(msg tea.MouseMsg, id string, col, row int) (tea.Cmd, bool) {
	entry := d.images[id]
	mouse := msg.Mouse()
	if _, ok := msg.(tea.MouseWheelMsg); !ok || mouse.Mod&tea.ModCtrl == 0 || entry.Tile == nil ||
		col < 0 || col >= entry.Cols || row < 0 || row >= entry.Rows {
		return nil, false
	}
	switch mouse.Button {
	case tea.MouseWheelUp:
		return d.Zoom(id, "zoom-in", (float64(col)+.5)/float64(entry.Cols), (float64(row)+.5)/float64(entry.Rows)), true
	case tea.MouseWheelDown:
		return d.Zoom(id, "zoom-out", (float64(col)+.5)/float64(entry.Cols), (float64(row)+.5)/float64(entry.Rows)), true
	}
	return nil, false
}

func (d *DiagramImages) Ready(request, generation uint64, token string, image DiagramImage) (string, tea.Cmd) {
	matchingPixels := image.Tile != nil && (!d.pixels.Known() ||
		image.Tile.Width == image.Cols*d.pixels.Width && image.Tile.Height == image.Rows*d.pixels.Height)
	for id, entry := range d.images {
		if request != 0 && request == entry.request && generation == d.generation && matchingPixels {
			entry.DiagramImage, entry.token, entry.view = image, token, image.Tile.View
			entry.request = 0
			d.images[id] = entry
			if id == d.pending {
				d.pending = ""
			}
			return id, nil
		}
	}
	for _, entry := range d.images {
		if entry.token == token {
			return "", nil
		}
	}
	if d.Release != nil && token != "" {
		return "", d.Release(token)
	}
	return "", nil
}

func (d *DiagramImages) Fail(request uint64, token string) (string, tea.Cmd) {
	for id, entry := range d.images {
		if token != "" && token == entry.token || token == "" && id == d.pending && request == entry.request {
			return id, d.Close(id)
		}
	}
	return "", nil
}

func (d *DiagramImages) Close(id string) tea.Cmd {
	entry, ok := d.images[id]
	if !ok {
		return nil
	}
	delete(d.images, id)
	var cancel, release tea.Cmd
	if d.pending == id {
		d.pending = ""
		cancel = d.Send(chatimage.Frame{Op: chatimage.OpDiagramCancel, Request: entry.request})
	}
	if entry.token != "" && d.Release != nil {
		release = d.Release(entry.token)
	}
	return tea.Sequence(cancel, release)
}

// Reconcile releases cards that left the pane, and refits visible cards after
// a new pane size, measured cell size or theme. A latest-input request
// replaces the one in flight.
func (d *DiagramImages) Reconcile(visible map[string]bool, cols, rows int, dark bool) ([]string, tea.Cmd) {
	var changed []string
	var cmds []tea.Cmd
	cols, rows = min(cols, d.maxCols), min(rows, d.maxRows)
	for _, id := range slices.Sorted(maps.Keys(d.images)) {
		entry := d.images[id]
		interrupted := entry.request != 0 && id != d.pending
		switch {
		case !visible[id] || cols <= 0 || rows <= 0:
			cmds = append(cmds, d.Close(id))
			changed = append(changed, id)
		case interrupted || entry.cols != cols || entry.rows != rows || entry.view.Dark != dark || entry.pixels != d.pixels:
			if d.pending == "" || d.pending == id {
				entry.view.Dark = dark
				if entry.fitted {
					entry.view.Scale = 0
				}
				cmds = append(cmds, d.ask(id, entry, cols, rows))
				changed = append(changed, id)
			}
		}
	}
	return changed, tea.Batch(cmds...)
}

func DiagramImageRows(height int) int { return min(max(1, height/2), max(1, height-4)) }
