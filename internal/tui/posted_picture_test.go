package tui

import (
	"context"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatimage"
)

func TestPostedPictureBrokerBypassesOrdinaryCacheAndRead(t *testing.T) {
	data := smallPNG(t)
	started := make(chan chatimage.Frame, 2)
	read := func(_ context.Context, _ string, frame chatimage.Frame) ([]byte, error) {
		started <- frame
		return data, nil
	}
	m, s := supportedBroker(t, read)
	ordinary := previewFrame(1)
	ordinary.Bytes = int64(len(data))
	posted := ordinary
	posted.Request, posted.Source = 2, chatimage.SourcePosted
	key := chatimage.CacheKey(ordinary, m.hostGeometry.width, m.hostGeometry.height)
	prepared, err := chatimage.Prepare(data, m.hostGeometry.width, m.hostGeometry.height, ordinary.MaxCols, ordinary.MaxRows)
	if err != nil {
		t.Fatal(err)
	}
	m.images.cache.Put(key, prepared)
	m.images.job = &imageJob{msg: imageMsg{session: s, frame: ordinary}, cellW: m.hostGeometry.width, cellH: m.hostGeometry.height}
	m.answerPreview(imageMsg{session: s, frame: posted})
	if len(m.images.job.followers) != 0 || len(started) != 0 {
		t.Fatal("the posted request inherited the pending ordinary read")
	}
	if _, shown := activeOne(m.imageRegistry, s); shown {
		t.Fatal("the posted request inherited cached pixels during another read")
	}
	m.images.job = nil
	if cmd := m.answerPreview(imageMsg{session: s, frame: posted}); cmd != nil || m.images.job == nil {
		t.Fatal("the posted request did not get its own read")
	}
	select {
	case frame := <-started:
		if frame != posted {
			t.Fatalf("read %+v, want %+v", frame, posted)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("posted read never ran")
	}
}
