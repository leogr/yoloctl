package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/followview"
	"github.com/leogr/yoloctl/internal/mermaid"
)

// Keep the first width cached and make the resized view go through a fresh
// text layout. A normal fitted result has no natural-column metadata.
type followResizeRenderer struct{}

func (r followResizeRenderer) Lookup(source string, width int, method ansi.Method) (mermaid.Result, bool) {
	if width != 138 {
		return mermaid.Result{}, false
	}
	return r.Render(context.Background(), source, width, method), true
}

func (followResizeRenderer) Render(context.Context, string, int, ansi.Method) mermaid.Result {
	return mermaid.Result{Status: mermaid.OK, Lines: []string{"Planner", "↓", "Check"}}
}

func TestStandaloneFollowRefitsOnResizeAndFocus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "flow.md")
	if err := os.WriteFile(path, []byte("# Fixture\n\n```mermaid\nflowchart TD\nPlanner --> Check\n```\n"), 0600); err != nil {
		t.Fatal(err)
	}
	img, done := probedImages(t, nil)
	defer img.close(io.Discard)
	requests := make(chan chatimage.Frame, 1)
	png := standalonePNG(t)
	img.prepareDiagram = func(_ context.Context, f chatimage.Frame, w, h int) (chatimage.Prepared, error) {
		view := f.Diagram.View
		if view.Scale == 0 {
			view.Scale = 1
		}
		requests <- f
		return chatimage.Prepared{PNG: png, Format: chatimage.FormatPNG, Cols: f.MaxCols, Rows: f.MaxRows,
			Tile: &chatimage.DiagramTile{View: view, Width: f.MaxCols * w, Height: f.MaxRows * h}}, nil
	}
	opts := followview.Options{Reader: followview.HostReader{Path: path}, Path: path, Format: followview.Markdown,
		Mermaid: followResizeRenderer{}, PictureLimit: 1}
	img.configureFollow(&opts)
	m := followview.New(t.Context(), opts)
	t.Cleanup(m.Close)
	host := opts.Wrap(m)
	dispatch := func(msg tea.Msg) string {
		var output strings.Builder
		queue := []tea.Msg{msg}
		for len(queue) != 0 {
			_, cmd := host.Update(queue[0])
			raw, next := runStandalone(cmd)
			output.WriteString(raw)
			queue = append(queue[1:], next...)
		}
		return output.String()
	}
	click := func(label string) {
		t.Helper()
		for y, line := range strings.Split(ansi.Strip(host.View().Content), "\n") {
			if at := strings.Index(line, label); at >= 0 {
				x := ansi.StringWidth(line[:at])
				mouse := tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}
				dispatch(tea.MouseClickMsg(mouse))
				dispatch(tea.MouseReleaseMsg(mouse))
				return
			}
		}
		t.Fatalf("Follow did not expose %q", label)
	}
	finish := func() chatimage.Frame {
		t.Helper()
		select {
		case msg := <-done:
			dispatch(msg)
		case <-time.After(2 * time.Minute):
			t.Fatal("Follow did not finish its raster job")
		}
		return <-requests
	}
	checkImage := func() {
		t.Helper()
		view := host.View().Content
		if len(img.active) != 1 || !strings.ContainsRune(view, kitty.Placeholder) ||
			!strings.Contains(ansi.Strip(view), "Actual size") {
			t.Fatalf("Follow lost its image: active=%v view=%q", img.active, ansi.Strip(view))
		}
	}
	dispatch(img.capability())
	dispatch(tea.WindowSizeMsg{Width: 140, Height: 40})
	click("Image")
	finish()
	dispatch(tea.KeyPressMsg{Code: '+', Text: "+"})
	finish()
	dispatch(tea.KeyPressMsg{Code: tea.KeyDown})
	panned := finish()
	first := img.active[0]
	checkImage()

	resize := dispatch(tea.WindowSizeMsg{Width: 110, Height: 32})
	checkImage()
	if !strings.Contains(resize, "\x1b[16t") {
		t.Fatal("standalone Follow does not measure cell pixels on resize")
	}
	if strings.Contains(resize, chatimage.DeleteSequence(first.ID)) || img.active[0] != first {
		t.Fatal("Follow released the placement before the narrower tile was ready")
	}
	refit := finish()
	checkImage()
	if refit.MaxCols != 108 || refit.MaxRows != 15 || refit.Diagram.View != panned.Diagram.View ||
		img.active[0].ID == first.ID || img.active[0].Token != first.Token || img.active[0].Order != first.Order {
		t.Fatalf("resize did not refit the same crop and placement: %+v %+v", refit, img.active)
	}
	if !host.View().ReportFocus || !strings.Contains(dispatch(tea.FocusMsg{}), "\x1b[16t") {
		t.Fatal("standalone Follow does not request focus events and measure on focus")
	}
	dispatch(uv.CellSizeEvent{Width: 14, Height: 25})
	checkImage()
	font := finish()
	checkImage()
	if font.MaxCols != refit.MaxCols || font.MaxRows != refit.MaxRows || font.Diagram.View != refit.Diagram.View ||
		img.active[0].Token != first.Token || img.cellW != 14 || img.cellH != 25 {
		t.Fatalf("font change did not refit the existing crop at the same grid: %+v %+v", font, img.active)
	}
	click("Text")
	if len(img.active) != 0 || !strings.Contains(ansi.Strip(host.View().Content), "Image") {
		t.Fatal("Text did not release the refitted tile and restore its drawing")
	}
}
