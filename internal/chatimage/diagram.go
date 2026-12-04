package chatimage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"unicode"
	"unicode/utf8"
)

const (
	OpDiagram       = "diagram"
	OpDiagramChunk  = "diagram-chunk"
	OpDiagramEnd    = "diagram-end"
	OpDiagramCancel = "diagram-cancel"

	// The renderer's existing request-frame bound also bounds an assembling
	// channel transfer. Individual parts fit the 16 KiB control framing.
	MaxDiagramSource = 1 << 20
	diagramChunkSize = 8 << 10
)

// CellPixels records the terminal owner's measured size of one text cell.
type CellPixels struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (p CellPixels) Known() bool {
	return p.Width > 0 && p.Width <= 4096 && p.Height > 0 && p.Height <= 4096
}

// DiagramView uses unscaled scene coordinates. Scale zero requests a fit.
type DiagramView struct {
	X, Y, Scale float64
	Dark        bool
}

func (v DiagramView) Valid() bool {
	return finite(v.X) && finite(v.Y) && finite(v.Scale) && v.Scale >= 0
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// DiagramTile describes the crop actually used, including the clamp at the
// scene edges. Pixel dimensions come from the terminal owner's measured cells.
type DiagramTile struct {
	View          DiagramView
	Width, Height int
}

func (t DiagramTile) Valid() bool {
	return t.View.Valid() && t.View.Scale > 0 && ValidPixels(t.Width, t.Height)
}

func ValidPixels(width, height int) bool {
	return width > 0 && height > 0 && width <= MaxDecodePixels/height
}

// DiagramTransfer names source by digest. Text is filled only inside the
// pane and after complete receipt in the terminal owner.
type DiagramTransfer struct {
	View DiagramView
	Text string `json:"-"`
	Hash string
	Size int
}

func DiagramFrame(generation, request uint64, cols, rows int, token, source string, view DiagramView) Frame {
	return Frame{V: ProtocolVersion, Op: OpDiagram, Generation: generation, Request: request, MaxCols: cols, MaxRows: rows, Token: token,
		Diagram: &DiagramTransfer{View: view, Text: source, Hash: diagramHash(source), Size: len(source)}}
}

func diagramHash(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}

// DiagramChip gives native copy a bounded one-line representation of the
// original fence's contents. In-view Copy code keeps the full fence.
func DiagramChip(source string) string {
	var text []rune
	for _, r := range source {
		if unicode.IsControl(r) {
			r = ' '
		}
		text = append(text, r)
		if len(text) == maxChipBytes {
			break
		}
	}
	return sanitizeChip(string(text))
}

func (d DiagramTransfer) validText() bool {
	return len(d.Text) == d.Size && utf8.ValidString(d.Text) && d.Hash == diagramHash(d.Text)
}

func (c *Conn) sendDiagram(f Frame) error {
	if f.Diagram == nil || !f.Diagram.validText() {
		return errors.New("chatimage: diagram transfer has invalid source")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.sendFrame(f); err != nil {
		return err
	}
	text := f.Diagram.Text
	for len(text) > 0 {
		n := min(len(text), diagramChunkSize)
		part := []byte(text[:n])
		if err := c.sendFrame(Frame{V: ProtocolVersion, Op: OpDiagramChunk, Request: f.Request, Chunk: &part}); err != nil {
			return err
		}
		text = text[n:]
	}
	return c.sendFrame(Frame{V: ProtocolVersion, Op: OpDiagramEnd, Request: f.Request})
}

func (c *Conn) readDiagram(f Frame) (Frame, error) {
	data := make([]byte, 0, f.Diagram.Size)
	for len(data) < f.Diagram.Size {
		part, err := c.receiveFrame()
		if err != nil || part.Op != OpDiagramChunk || part.Request != f.Request || len(*part.Chunk) > f.Diagram.Size-len(data) {
			return Frame{}, ErrFraming
		}
		data = append(data, (*part.Chunk)...)
	}
	end, err := c.receiveFrame()
	if err != nil || end.Op != OpDiagramEnd || end.Request != f.Request {
		return Frame{}, ErrFraming
	}
	f.Diagram.Text = string(data)
	if !f.Diagram.validText() {
		return Frame{}, ErrFraming
	}
	return f, nil
}
