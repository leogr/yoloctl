package tui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatimage"
)

// screenGIF is an animated 40×20 GIF whose first frame is 10×10 at (5, 5):
// its preview is placed by the logical screen, not the frame.
func screenGIF(t *testing.T) []byte {
	t.Helper()
	first := image.NewPaletted(image.Rect(5, 5, 15, 15), palette.Plan9)
	second := image.NewPaletted(image.Rect(0, 0, 40, 20), palette.Plan9)
	var b bytes.Buffer
	g := &gif.GIF{Image: []*image.Paletted{first, second}, Delay: []int{5, 5},
		Config: image.Config{Width: 40, Height: 20, ColorModel: color.Palette(palette.Plan9)}}
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The TUI host's ready frame names what it decoded: a GIF is drawn on its
// logical screen (4×1 cells for 40×20 pixels, not the 10×10 frame's 1×1)
// and its ready frame says gif and animated (archyFable, slice 2 review).
func TestBrokerReadyNamesAGIFsFormat(t *testing.T) {
	data := screenGIF(t)
	m, s := supportedBroker(t, func(context.Context, string, chatimage.Frame) ([]byte, error) { return data, nil })
	m.imageHandler()(s, previewFrame(7))
	deadline := time.Now().Add(10 * time.Second)
	for {
		rawOutput(m.syncImages(), m)
		if _, ok := activeOne(m.imageRegistry, s); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("preview never registered")
		}
		time.Sleep(5 * time.Millisecond)
	}
	p, _ := activeOne(m.imageRegistry, s)
	if p.Cols != 4 || p.Rows != 1 {
		t.Fatalf("placement %+v: not the logical screen", p)
	}
	// The token may reach the grid before the rest of the ready frame.
	var grid string
	pump(t, m, s, func() bool {
		grid = s.GridText()
		_, tail, _ := strings.Cut(grid, p.Token)
		return strings.Contains(grid, `"op":"ready"`) && strings.Contains(tail, "}")
	})
	if !strings.Contains(grid, `"format":"gif","animated":true`) {
		t.Fatalf("ready frame without the GIF's format: %q", grid)
	}
}
