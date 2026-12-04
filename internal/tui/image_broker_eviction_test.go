package tui

import (
	"testing"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/tui/term"
)

// Two cache hits arrive before the next broker update. Capture the real
// image channel's outgoing frames and run the returned transmit commands.
func TestBrokerAnswersEvictedCachedPreview(t *testing.T) {
	m, s := supportedBroker(t, nil)
	limit := 1
	if m.cfg == nil {
		m.cfg = &config.TUI{}
	}
	m.cfg.Seams.ImagePreviews = &limit
	first := previewFrame(1)
	first.Auto = true
	second := previewFrame(2)
	second.Artifact = "11111111-89ab-cdef-0123-456789abcdef"
	second.SHA256 = "1123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	p, err := chatimage.Prepare(smallPNG(t), 10, 20, 60, 30)
	if err != nil {
		t.Fatal(err)
	}
	m.images.cache.Put(chatimage.CacheKey(first, 10, 20), p)
	m.images.cache.Put(chatimage.CacheKey(second, 10, 20), p)
	replies := map[uint64]chatimage.Frame{}
	m.images.queue = func(_ *term.Session, f chatimage.Frame) bool {
		if f.Op == chatimage.OpReady || f.Op == chatimage.OpError {
			replies[f.Request] = f
		}
		return true
	}
	m.imageHandler()(s, first)
	m.imageHandler()(s, second)
	rawOutput(m.syncImages(), m)
	if len(m.imageRegistry.Active(s)) != 1 || replies[2].Op != chatimage.OpReady {
		t.Fatalf("fixture misplaced manual image, replies %v", replies)
	}
	if response := replies[1]; response.Op != chatimage.OpError || response.Code != "evicted" || response.Token == "" {
		t.Errorf("want evicted reply for the oldest request, got %+v", response)
	}
}

func TestBrokerClearsPlacementsWhenEvictionCannotBeQueued(t *testing.T) {
	m, s := supportedBroker(t, nil)
	limit := 1
	if m.cfg == nil {
		m.cfg = &config.TUI{}
	}
	m.cfg.Seams.ImagePreviews = &limit
	p, err := chatimage.Prepare(smallPNG(t), 10, 20, 60, 30)
	if err != nil {
		t.Fatal(err)
	}
	m.images.queue = func(_ *term.Session, f chatimage.Frame) bool { return f.Code != "evicted" }
	rawOutput(m.showPrepared(s, previewFrame(1), 1, p), m)
	if cmd := m.showPrepared(s, previewFrame(2), 1, p); cmd != nil || len(m.imageRegistry.Active(s)) != 0 {
		t.Fatal("an undelivered eviction left an active placement")
	}
}

func TestDiagramZoomAndEvictionUseThePaneImageRegistry(t *testing.T) {
	m, s := supportedBroker(t, nil)
	limit := 2
	if m.cfg == nil {
		m.cfg = &config.TUI{}
	}
	m.cfg.Seams.ImagePreviews = &limit
	ready := map[uint64]chatimage.Frame{}
	m.images.queue = func(_ *term.Session, f chatimage.Frame) bool { ready[f.Request] = f; return true }
	pixels, err := chatimage.Prepare(smallPNG(t), 10, 20, 60, 30)
	if err != nil {
		t.Fatal(err)
	}
	diagram := pixels
	diagram.Tile = &chatimage.DiagramTile{Width: 10, Height: 20, View: chatimage.DiagramView{Scale: 1}}
	frame := chatimage.DiagramFrame(1, 21, 60, 30, "", "flowchart LR\nA-->B", chatimage.DiagramView{})
	rawOutput(m.showDiagram(s, frame, 1, diagram), m)
	oldest := ready[21]
	rawOutput(m.showPrepared(s, previewFrame(22), 1, pixels), m)

	frame.Request, frame.Token = 23, oldest.Token
	rawOutput(m.showDiagram(s, frame, 1, diagram), m)
	if resized := ready[23]; resized.Op != chatimage.OpReady || resized.Token != oldest.Token || resized.Order != oldest.Order || resized.ID == oldest.ID || resized.Tile == nil {
		t.Fatalf("refit created a new placement: %+v", resized)
	}
	rawOutput(m.showPrepared(s, previewFrame(24), 1, pixels), m)
	if gone := ready[23]; gone.Code != "evicted" || gone.Token != oldest.Token {
		t.Fatalf("third image did not evict the oldest diagram: %+v", gone)
	}
	active := m.imageRegistry.Active(s)
	if len(active) != 2 || active[0].Request != 22 || active[1].Request != 24 {
		t.Fatalf("wrong retained placements: %+v", active)
	}
}
