package markdownview

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

const IntentDiagram ActionKind = 37

// DiagramID identifies a particular fence and source revision within a view.
func DiagramID(owner string, occurrence int, source string) string {
	return fmt.Sprintf("%s\x00%d\x00%x", owner, occurrence, sha256.Sum256([]byte(source)))
}

// DiagramPosition is local to one fence occurrence, independent of the grid.
type DiagramPosition struct {
	Row, Column int
	Source      bool
}

type DiagramControls struct {
	ID, Range         string
	Panning           bool
	Source            bool
	Image, OfferImage bool
}

// Crop limits an overflowing drawing to its card interior and half the body
// height. A drawing that fits retains its original rows and presentation.
func (p DiagramPosition) Crop(id string, lines []string, columns, width, height int, method ansi.Method, panning bool) (Diagram, DiagramPosition) {
	if columns == 0 {
		for _, line := range lines {
			columns = max(columns, method.StringWidth(line))
		}
	}
	width = max(1, width)
	clipped := columns > width || height > 0 && len(lines) > max(1, height-3)
	if clipped {
		height = max(1, height/2)
	} else {
		height = len(lines)
	}
	p.Row = min(max(p.Row, 0), max(0, len(lines)-height))
	p.Column = min(max(p.Column, 0), max(0, columns-width))
	if !clipped && !p.Source {
		return Diagram{Lines: lines}, p
	}
	controls := DiagramControls{ID: id, Panning: panning, Source: p.Source}
	if p.Source {
		return Diagram{Controls: controls}, p
	}
	lastRow, lastColumn := min(p.Row+height, len(lines)), min(p.Column+width, columns)
	controls.Range = fmt.Sprintf("Rows %d–%d/%d  Cols %d–%d/%d", p.Row+1, lastRow, len(lines), p.Column+1, lastColumn, columns)
	visible := make([]string, 0, lastRow-p.Row)
	for _, line := range lines[p.Row:lastRow] {
		visible = append(visible, diagramCells(method, line, p.Column, lastColumn))
	}
	return Diagram{Lines: visible, Clipped: true, Controls: controls}, p
}

// diagramCells retains whole clusters. A wide cluster that crosses a crop
// boundary contributes spaces just for its visible cells.
func diagramCells(method ansi.Method, line string, lo, hi int) string {
	var text strings.Builder
	var state byte
	for col := 0; len(line) > 0 && col < hi; {
		cluster, cells, n, next := DisplaySequence(method, line, state)
		end := col + cells
		switch {
		case col >= lo && end <= hi:
			text.WriteString(cluster)
		case end > lo:
			text.WriteString(strings.Repeat(" ", min(end, hi)-max(col, lo)))
		}
		col, line, state = end, line[n:], next
	}
	return text.String()
}

func diagramControlLine(controls DiagramControls, theme spaceview.Theme) DisplayLine {
	line := DisplayLine{Decor: true, DiagramID: controls.ID}
	add := func(label, action string) {
		if line.Text != "" {
			start := len(line.Text)
			line.Text += "  "
			line.Pieces = append(line.Pieces, Piece{Start: start, End: len(line.Text)})
		}
		start := len(line.Text)
		line.Text += label
		piece := Piece{Start: start, End: len(line.Text), Style: spaceview.Style{FG: theme.Dim}}
		if action != "" {
			piece.Act = Action{Kind: IntentDiagram, Value: controls.ID, Extra: action}
			piece.Style.FG = theme.Label
		}
		line.Pieces = append(line.Pieces, piece)
	}
	if controls.Source {
		add("Text", "text")
	} else {
		label := "Pan"
		if controls.Panning {
			label = "▸ Pan"
		}
		if controls.Image || controls.Range != "" {
			add(label, "pan")
		}
		if controls.Image {
			add("−", "zoom-out")
			add("+", "zoom-in")
			add("Fit", "fit")
			add("Actual size", "actual")
			add("Text", "text")
		}
		add("Source", "source")
		if controls.Range != "" {
			add(controls.Range, "")
		}
	}
	if controls.OfferImage {
		add("Image", "image")
	}
	return line
}
