package tui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui/term"
)

func linkedFrame(request uint64, path string) chatimage.Frame {
	return chatimage.Frame{V: 1, Op: chatimage.OpPreview, Generation: 1, Request: request, Source: chatimage.SourceFile,
		Path: path, Chip: "▣ Build flow", MaxCols: 60, MaxRows: 30}
}

// A Follow pane's pictures are read through its own registered navigation
// context, afresh at every Show: never from the cache, never outside the
// root, never before the pane registered its context, and a Follow pane's
// artifact request reads nothing.
func TestLinkedPicturesReadAfreshInsideThePaneContext(t *testing.T) {
	data := smallPNG(t)
	var linked, artifacts atomic.Int32
	var got []string
	m, s := supportedBroker(t, func(context.Context, string, chatimage.Frame) ([]byte, error) {
		artifacts.Add(1)
		return data, nil
	})
	old := ReadLinkedImage
	ReadLinkedImage = func(_ context.Context, c filelink.Context, path string) ([]byte, error) {
		linked.Add(1)
		got = append(got, c.Mode+":"+c.Root+":"+path)
		return data, nil
	}
	t.Cleanup(func() { ReadLinkedImage = old })
	nav := &atomic.Pointer[filelink.Context]{}
	follow := m.imageHandlerFor("dev", true, nav)
	settle := func(want bool) (chatimage.Placement, bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			rawOutput(m.syncImages(), m)
			if p, ok := activeOne(m.imageRegistry, s); ok {
				return p, true
			}
			if !want && time.Now().After(deadline.Add(-2500*time.Millisecond)) || time.Now().After(deadline) {
				if want {
					t.Fatal("picture never registered")
				}
				return chatimage.Placement{}, false
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	hide := func(p chatimage.Placement) {
		t.Helper()
		follow(s, chatimage.Frame{V: 1, Op: chatimage.OpRelease, Token: p.Token})
		rawOutput(m.syncImages())
	}
	// Before the pane registered its context: nothing is read.
	follow(s, linkedFrame(1, "/workdir/docs/img/flow.png"))
	if _, ok := settle(false); ok || linked.Load() != 0 {
		t.Fatalf("read before the context: %d", linked.Load())
	}
	nav.Store(&filelink.Context{Mode: "vm", Space: "dev", Base: "/workdir/docs", Root: "/workdir"})
	// Inside the root: read, shown; shown again: read again.
	follow(s, linkedFrame(2, "/workdir/docs/img/flow.png"))
	first, _ := settle(true)
	// Its pixels are not kept: a linked picture is never answered from the
	// cache, and would take a posted image's place there.
	if _, cached := m.images.cache.Get(chatimage.CacheKey(linkedFrame(2, "/workdir/docs/img/flow.png"), m.hostGeometry.width, m.hostGeometry.height)); cached {
		t.Fatal("the TUI kept a linked picture in its cache")
	}
	hide(first)
	follow(s, linkedFrame(3, "/workdir/docs/img/flow.png"))
	again, _ := settle(true)
	hide(again)
	if linked.Load() != 2 || got[0] != "vm:/workdir:/workdir/docs/img/flow.png" {
		t.Fatalf("reads %d %v: a linked picture must be read afresh", linked.Load(), got)
	}
	// Outside the root, and an artifact request from a Follow pane: nothing.
	follow(s, linkedFrame(4, "/etc/flow.png"))
	follow(s, previewFrame(5))
	if _, ok := settle(false); ok || linked.Load() != 2 || artifacts.Load() != 0 {
		t.Fatalf("outside the root or an artifact from Follow was read: linked %d artifacts %d", linked.Load(), artifacts.Load())
	}
}

// A chat pane may still ask for posted files, and its linked pictures go
// through its own context too.
func TestChatPaneAsksForBothSources(t *testing.T) {
	data := smallPNG(t)
	var artifacts atomic.Int32
	m, s := supportedBroker(t, func(context.Context, string, chatimage.Frame) ([]byte, error) {
		artifacts.Add(1)
		return data, nil
	})
	old := ReadLinkedImage
	var linked atomic.Int32
	ReadLinkedImage = func(context.Context, filelink.Context, string) ([]byte, error) { linked.Add(1); return data, nil }
	t.Cleanup(func() { ReadLinkedImage = old })
	nav := &atomic.Pointer[filelink.Context]{}
	nav.Store(&filelink.Context{Mode: "vm", Space: "dev", Base: "/workdir", Root: "/workdir"})
	chat := m.imageHandlerFor("dev", false, nav)
	for _, f := range []chatimage.Frame{previewFrame(1), linkedFrame(2, "/workdir/img/a.png")} {
		chat(s, f)
		deadline := time.Now().Add(5 * time.Second)
		for {
			rawOutput(m.syncImages(), m)
			if p, ok := activeOne(m.imageRegistry, s); ok {
				chat(s, chatimage.Frame{V: 1, Op: chatimage.OpRelease, Token: p.Token})
				rawOutput(m.syncImages())
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s never registered", map[bool]string{true: "linked", false: "artifact"}[f.Source != ""])
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if artifacts.Load() != 1 || linked.Load() != 1 {
		t.Fatalf("artifacts %d linked %d", artifacts.Load(), linked.Load())
	}
}

// The context a Follow pane registers over its private channel is the one
// its picture requests are read inside; a changed one is refused and a
// second registration never replaces the first.
func TestFollowRegistrationBindsItsPictures(t *testing.T) {
	m := newTestModel(t, 80, 8)
	args := []string{"follow", "--space", "dev", "--link-root=/p", "/p/docs/a.md"}
	nav := &atomic.Pointer[filelink.Context]{}
	handler := m.tabRequestHandler(args, new(atomic.Pointer[term.Session]), nav)
	c := filelink.Context{Mode: "vm", Space: "dev", Base: "/p/docs", Root: "/p"}
	bad := termio.NavigationRegistration(filelink.Context{Mode: "vm", Space: "dev", Base: "/", Root: "/"})
	bad.FollowPath, bad.FollowBounded = "/a.md", true
	handler(bad)
	if nav.Load() != nil {
		t.Fatal("a changed context was bound")
	}
	r := termio.NavigationRegistration(c)
	r.FollowPath, r.FollowBounded = "/p/docs/a.md", true
	handler(r)
	if got := nav.Load(); got == nil || *got != c {
		t.Fatalf("bound %+v", got)
	}
	other := termio.NavigationRegistration(filelink.Context{Mode: "vm", Space: "dev", Base: "/p", Root: "/p"})
	other.FollowPath, other.FollowBounded = "/p/a.md", true
	handler(other)
	if got := nav.Load(); *got != c {
		t.Fatalf("a second registration replaced the first: %+v", got)
	}
}
