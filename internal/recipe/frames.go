package recipe

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/leogr/yoloctl/internal/boxuse"
)

type screenReply struct {
	Type   string              `json:"type"`
	Screen *boxuse.Observation `json:"screen"`
}

func (r screenReply) frame() (Frame, bool) {
	if r.Screen == nil || !r.Screen.Full {
		return Frame{}, false
	}
	return ObservationFrame(*r.Screen), true
}

// ObservationFrame uses the same visible rows and input in live and saved views.
func ObservationFrame(s boxuse.Observation) Frame {
	return Frame{Revision: s.Revision, Lines: s.Lines, Rows: s.Rows, Cols: s.Cols, StartRow: s.StartRow, Truncated: s.Truncated,
		CursorRow: s.Cursor.Row, CursorCol: s.Cursor.Col, CursorVisible: s.Cursor.Visible, PeerRevision: s.Input.PeerRevision, Holding: s.Holding,
		LastNonFocus: s.Input.LastNonFocus, Full: s.Full, CursorSuffixStyle: s.CursorSuffixStyle}
}

// ScreenFrame decodes one box use reply carrying a full screen; ok is false
// for a reply without one (a delta, or no screen at all).
func ScreenFrame(data []byte) (f Frame, ok bool, err error) {
	var r screenReply
	if err := json.Unmarshal(data, &r); err != nil {
		return Frame{}, false, err
	}
	f, ok = r.frame()
	return f, ok, nil
}

// ReadFrames reads recorded `box use` replies (JSON lines) and returns every
// full screen in order. Replies that carry no full screen are skipped.
func ReadFrames(r io.Reader) ([]Frame, error) {
	var out []Frame
	dec := json.NewDecoder(r)
	for n := 1; ; n++ {
		var reply screenReply
		if err := dec.Decode(&reply); err == io.EOF {
			return out, nil
		} else if err != nil {
			return nil, fmt.Errorf("reply %d: %v", n, err)
		}
		if f, ok := reply.frame(); ok && reply.Type == "screen" && len(f.Lines) > 0 {
			out = append(out, f)
		}
	}
}
