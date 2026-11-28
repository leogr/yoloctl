package chatui

import "testing"

func TestViewWindowTitleUsesSpace(t *testing.T) {
	for _, tc := range []struct{ space, want string }{
		{"lab", "yoloctl⇢lab · chat"},
		{"default", "yoloctl · chat"},
	} {
		m := New(Options{Space: tc.space, Channel: "#space"})
		m.width, m.height = 80, 24
		if got := m.View().WindowTitle; got != tc.want {
			t.Errorf("space %q: chat window title %q; want %q", tc.space, got, tc.want)
		}
	}
}
