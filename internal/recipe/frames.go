package recipe

import (
	"encoding/json"
	"fmt"
	"io"
)

// screenReply is a box use reply with its screen, as far as a run reads it.
type screenReply struct {
	Type   string `json:"type"`
	Screen *struct {
		Revision uint64 `json:"revision"`
		Rows     int    `json:"rows"`
		Cols     int    `json:"cols"`
		Holding  bool   `json:"holding"`
		Input    struct {
			PeerRevision uint64 `json:"peer_revision"`
		} `json:"input"`
		StartRow  int  `json:"start_row"`
		Truncated bool `json:"truncated"`
		Cursor    struct {
			Row int `json:"row"`
			Col int `json:"col"`
		} `json:"cursor"`
		Full  bool     `json:"full"`
		Lines []string `json:"lines"`
	} `json:"screen"`
}

func (r screenReply) frame() (Frame, bool) {
	s := r.Screen
	if s == nil || !s.Full {
		return Frame{}, false
	}
	return Frame{Revision: s.Revision, Lines: s.Lines, Rows: s.Rows, Cols: s.Cols, StartRow: s.StartRow, Truncated: s.Truncated,
		CursorRow: s.Cursor.Row, CursorCol: s.Cursor.Col, PeerRevision: s.Input.PeerRevision, Holding: s.Holding}, true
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
