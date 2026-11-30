package main

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/chatui"
)

// The standalone chat keeps up to seams.image_previews previews too: at
// limit 2 two stay, a third deletes the oldest image.
func TestStandaloneKeepsUpToTheLimit(t *testing.T) {
	data := standalonePNG(t)
	img, sent := probedImages(t, func(context.Context, string, chatimage.Frame) ([]byte, error) { return data, nil })
	img.limit = 2
	_, first := showStandalone(t, img, sent, 1)
	out, second := showStandalone(t, img, sent, 2)
	if strings.Contains(out, chatimage.DeleteSequence(first.ID)) || len(img.active) != 2 {
		t.Fatalf("the second closed the first: %q active %d", out, len(img.active))
	}
	out, _ = showStandalone(t, img, sent, 3, first)
	if !strings.HasPrefix(out, chatimage.DeleteSequence(first.ID)) || len(img.active) != 2 || img.active[0].ID != second.ID {
		t.Fatalf("the third did not close the oldest: %q", out)
	}
}

// The same file at the same size asked twice during its read is one read
// and two placements; a person's request ends an automatic read.
func TestStandaloneSameFileSharesOneRead(t *testing.T) {
	var reads atomic.Int32
	release := make(chan struct{})
	data := standalonePNG(t)
	img, sent := probedImages(t, func(context.Context, string, chatimage.Frame) ([]byte, error) {
		reads.Add(1)
		<-release
		return data, nil
	})
	img.limit = 2
	if cmd, _ := img.update(standaloneRequest(1)); cmd != nil {
		t.Fatal("no job")
	}
	if cmd, _ := img.update(standaloneRequest(2)); cmd != nil {
		t.Fatal("the same file did not join the read")
	}
	close(release)
	cmd, _ := img.update(<-sent)
	_, msgs := runStandalone(cmd)
	var readies []chatui.PreviewReadyMsg
	for _, m := range msgs {
		if r, ok := m.(chatui.PreviewReadyMsg); ok {
			readies = append(readies, r)
		}
	}
	if reads.Load() != 1 || len(readies) != 2 || readies[0].Token == readies[1].Token {
		t.Fatalf("reads %d readies %+v", reads.Load(), readies)
	}

	// An automatic read gives way to a person's request at once.
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	img, _ = probedImages(t, func(ctx context.Context, _ string, f chatimage.Frame) ([]byte, error) {
		select {
		case <-hold:
		case <-ctx.Done():
		}
		return nil, ctx.Err()
	})
	auto := standaloneRequest(3)
	auto.frame.Auto, auto.req.Auto = true, true
	img.update(auto)
	person := standaloneRequest(4)
	person.frame.Artifact = "22222222-89ab-cdef-0123-456789abcdef"
	cmd, _ = img.update(person)
	_, msgs = runStandalone(cmd)
	if len(msgs) != 1 || msgs[0].(chatui.PreviewErrorMsg).Request != 3 || msgs[0].(chatui.PreviewErrorMsg).Code != "busy" || img.job == nil || img.job.req.Request != 4 {
		t.Fatalf("replies %v job %+v", msgs, img.job)
	}
}

// A person's request the cache answers ends an automatic read in flight
// too, so a late automatic result never replaces the person's image
// (archyAstra r1 3).
func TestStandaloneCachedRequestEndsAnAutomaticRead(t *testing.T) {
	data := standalonePNG(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	img, sent := probedImages(t, func(ctx context.Context, _ string, f chatimage.Frame) ([]byte, error) {
		if f.Auto {
			select {
			case <-hold:
			case <-ctx.Done():
			}
			return nil, ctx.Err()
		}
		return data, nil
	})
	_, b := showStandalone(t, img, sent, 1) // B is now in the cache
	auto := standaloneRequest(2)
	auto.frame.Artifact = "44444444-89ab-cdef-0123-456789abcdef"
	auto.frame.Auto, auto.req.Auto = true, true
	img.update(auto)
	again := standaloneRequest(3)
	cmd, _ := img.update(again)
	_, msgs := runStandalone(cmd)
	var busy, ready bool
	for _, m := range msgs {
		switch m := m.(type) {
		case chatui.PreviewErrorMsg:
			busy = busy || m.Request == 2 && m.Code == "busy"
		case chatui.PreviewReadyMsg:
			ready = ready || m.Request == 3
		}
	}
	if !busy || !ready || img.job != nil || len(img.active) == 0 || img.active[len(img.active)-1].ID == b.ID {
		t.Fatalf("busy %v ready %v job %+v active %+v", busy, ready, img.job, img.active)
	}
}
