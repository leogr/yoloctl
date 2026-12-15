package recipe

import (
	"strings"
	"testing"
)

func TestSavedFrameCursorVisibility(t *testing.T) {
	const replies = `{"type":"screen","screen":{"full":true,"cursor":{"row":0,"col":1,"visible":true},"lines":["test"]}}
{"type":"screen","screen":{"full":true,"cursor":{"row":0,"col":1,"visible":false},"lines":["test"]}}
{"type":"screen","screen":{"full":true,"cursor":{"row":0,"col":1},"lines":["test"]}}`
	frames, err := ReadFrames(strings.NewReader(replies))
	if err != nil || len(frames) != 3 || !frames[0].CursorVisible || frames[1].CursorVisible || frames[2].CursorVisible {
		t.Fatalf("saved frames = %+v, error = %v", frames, err)
	}
}

func TestSavedFrameDropsUnsupportedSuffixEvidence(t *testing.T) {
	for _, style := range []string{
		`{"row":0,"start":1,"end":4,"style":{"faint":true}}`,
		`{"row":0,"start":1,"end":4,"pending_wrap":false,"style":{"faint":true,"unknown":true}}`,
	} {
		raw := `{"type":"screen","screen":{"full":true,"cursor":{"row":0,"col":1,"visible":true},"lines":["test"],"cursor_suffix_style":` + style + `}}`
		frame, ok, err := ScreenFrame([]byte(raw))
		if err != nil || !ok || !frame.CursorVisible || frame.CursorSuffixStyle.End != 0 {
			t.Fatalf("frame = %+v, accepted = %v, error = %v", frame, ok, err)
		}
	}
}
