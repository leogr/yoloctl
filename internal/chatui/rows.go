package chatui

import (
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/tui/spaceview"
)

const (
	actNone     actionKind = iota
	actLink                                             // value: URL
	actAuthor                                           // value: authenticated account ("" if unknown), extra: nick
	actReply                                            // value: replied-to message ID
	actMention                                          // value: mentioned nick
	actRef                 = markdownview.IntentMessage // value: referenced message's server ID
	actFilter   actionKind = iota                       // shows all messages again
	actCopyCode                                         // value: a fenced block's code, copied as is
)

// actPreview toggles an image preview (value: the message's server ID). It is
// numbered past markdownview's shared intents (up to 8).
const actPreview actionKind = 16

// actPin is a message's pin mark ⊡ (value: the message's server ID),
// numbered after actChoice (17) and actYourCall (18): it pins or unpins for a
// channel operator, and opens Pinned for anyone else.
const actPin actionKind = 19

type rowKind int

const (
	rowBody rowKind = iota
	rowHeader
	rowDecor // reply labels, fence frames, separators, errors and limits
	rowSpacer
	// rowEvent is a room notice (join, part, role, topic, guidance). It is
	// keyed to the preceding message only to anchor the reading position:
	// it never shows that message's marks, and clicking it selects nothing.
	rowEvent
	rowPeek // a border or body row of the Your call terminal frame
)

// transcriptRow is one display row. key/line/offset anchor the reading
// position; body rows also carry [offset, end) of their display line, so a
// selection maps back to exact bytes regardless of wrapping. A wrapped
// table row shows only frags of that range.
type transcriptRow struct {
	key          string
	line, offset int
	end          int
	kind         rowKind
	runs         []run
	// fill paints the cells after the runs, e.g. a code block background.
	fill  spaceview.Color
	frags [][2]int
}

// holds reports whether a wrapped table row shows the display-line byte at
// offset: its [offset, end) envelope alone does not prove it.
func (r transcriptRow) holds(offset int) bool {
	for _, f := range r.frags {
		if f[0] <= offset && offset < f[1] {
			return true
		}
	}
	return false
}

// nextFrag returns where the row's first cell fragment after offset starts,
// or -1: the next text a table shows after an offset in its padding or
// separators.
func (r transcriptRow) nextFrag(offset int) int {
	next := -1
	for _, f := range r.frags {
		if f[0] > offset && (next < 0 || f[0] < next) {
			next = f[0]
		}
	}
	return next
}
