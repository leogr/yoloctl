package uv

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// NUL represents the unprinted continuation in an outer display string.
// The styled decoder consumes it before the screen cell can reach the writer.
const vs16Continuation = "\x00"

func narrowVS16(cluster string) bool {
	return strings.Contains(cluster, "\ufe0f") && ansi.WcWidth.StringWidth(cluster) == 1
}

// PreserveVS16Width marks a cell whose continuation survived composition.
func (c *Cell) PreserveVS16Width() {
	c.preserveVS16Width = c.Width == 2 && narrowVS16(c.Content)
}

// PreserveVS16DisplayRow annotates a clipped display row without rewriting
// its styling or hyperlinks.
func PreserveVS16DisplayRow(row string) string {
	if !strings.Contains(row, "\ufe0f") {
		return row
	}
	var out strings.Builder
	p := ansi.GetParser()
	defer ansi.PutParser(p)
	var state byte
	for len(row) > 0 {
		seq, width, n, next := ansi.DecodeSequence(row, state, p)
		if n == 1 && row[0] > 0x1f && row[0] < 0x7f && len(row) > 1 && row[1] >= 0xc0 {
			seq, width = ansi.FirstGraphemeCluster(row, ansi.GraphemeWidth)
			n = len(seq)
		}
		out.WriteString(seq)
		if width == 2 && narrowVS16(seq) {
			out.WriteString(vs16Continuation)
		}
		row, state = row[n:], next
	}
	return out.String()
}
