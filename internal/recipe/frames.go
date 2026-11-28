package recipe

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
)

// ReadFrames reads recorded `box use` replies (JSON lines) and returns every
// full screen in order. Replies that carry no full screen are skipped.
func ReadFrames(r io.Reader) ([]Frame, error) {
	var out []Frame
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	line := 0
	for sc.Scan() {
		line++
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		var reply struct {
			Type   string `json:"type"`
			Screen *struct {
				Revision uint64 `json:"revision"`
				Cursor   struct {
					Row int `json:"row"`
					Col int `json:"col"`
				} `json:"cursor"`
				Full  bool     `json:"full"`
				Lines []string `json:"lines"`
			} `json:"screen"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil {
			return nil, fmt.Errorf("line %d: %v", line, err)
		}
		s := reply.Screen
		if reply.Type != "screen" || s == nil || !s.Full || len(s.Lines) == 0 {
			continue
		}
		out = append(out, Frame{Revision: s.Revision, Lines: s.Lines, CursorRow: s.Cursor.Row, CursorCol: s.Cursor.Col})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
