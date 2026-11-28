package recipe

import (
	"encoding/json"
	"fmt"
	"io"
)

// ReadFrames reads recorded `box use` replies (JSON lines) and returns every
// full screen in order. Replies that carry no full screen are skipped.
func ReadFrames(r io.Reader) ([]Frame, error) {
	var out []Frame
	dec := json.NewDecoder(r)
	for n := 1; ; n++ {
		var reply struct {
			Type   string `json:"type"`
			Screen *struct {
				Revision  uint64 `json:"revision"`
				Rows      int    `json:"rows"`
				StartRow  int    `json:"start_row"`
				Truncated bool   `json:"truncated"`
				Cursor    struct {
					Row int `json:"row"`
					Col int `json:"col"`
				} `json:"cursor"`
				Full  bool     `json:"full"`
				Lines []string `json:"lines"`
			} `json:"screen"`
		}
		if err := dec.Decode(&reply); err == io.EOF {
			return out, nil
		} else if err != nil {
			return nil, fmt.Errorf("reply %d: %v", n, err)
		}
		s := reply.Screen
		if reply.Type != "screen" || s == nil || !s.Full || len(s.Lines) == 0 {
			continue
		}
		out = append(out, Frame{Revision: s.Revision, Lines: s.Lines, Rows: s.Rows, StartRow: s.StartRow, Truncated: s.Truncated, CursorRow: s.Cursor.Row, CursorCol: s.Cursor.Col})
	}
}
