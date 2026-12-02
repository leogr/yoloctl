package main

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
)

// #8: a background catalog read whose own wait runs out on a live link is
// reported as expired, with its cause in the private host log; a read that
// fails for another reason keeps its plain failure.
func TestChatCatalogRefreshExpiryWarnsAndLogsCause(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	old := chatCatalogReadWait
	chatCatalogReadWait = 50 * time.Millisecond
	t.Cleanup(func() { chatCatalogReadWait = old })
	hostLog := func() string {
		t.Helper()
		path, err := layout.HostDiagnosticsLogPath()
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return string(b)
	}
	session := func(call func(context.Context, controller.Request, controller.ClientIO) error) *chatSession {
		l := &chatLink{id: 3, ctx: t.Context(), catalogs: make(chan chatstream.Catalog, 1)}
		return &chatSession{ctx: t.Context(), link: l, target: controllerTarget{Space: "work", Call: call}}
	}
	// expiries returns the host log's expiry records, one per line.
	expiries := func() []string {
		var out []string
		for _, line := range strings.Split(hostLog(), "\n") {
			if strings.Contains(line, `"chat catalog refresh"`) {
				out = append(out, line)
			}
		}
		return out
	}
	// newExpiry requires exactly one expiry record since seen, naming the
	// space and every part of its cause on that line.
	newExpiry := func(seen int, parts ...string) int {
		t.Helper()
		records := expiries()
		if len(records) != seen+1 {
			t.Fatalf("expected one new expiry record, got %d: %q", len(records)-seen, records)
		}
		line := records[seen]
		for _, part := range append(parts, `space="work"`) {
			if !strings.Contains(line, part) {
				t.Fatalf("expiry record lacks %q: %q", part, line)
			}
		}
		return len(records)
	}
	result := func(msg any) chatui.RefreshResultMsg {
		t.Helper()
		r, ok := msg.(chatui.RefreshResultMsg)
		if !ok || r.Err == nil {
			t.Fatalf("expected a refresh failure, got %#v", msg)
		}
		return r
	}

	// The bridge writes its reason, then is killed at the deadline.
	s := session(func(ctx context.Context, _ controller.Request, streams controller.ClientIO) error {
		_, _ = io.WriteString(streams.Err, "VM: vsock connect: distinctive-cause-7f3\n")
		<-ctx.Done()
		return &controller.ExitError{Status: 255}
	})
	var msg any
	withoutCatalogTerminalWrites(t, func() { msg = s.refreshCatalogRead(nil, s.readCatalog) })
	if r := result(msg); !r.Expired || !strings.Contains(r.Err.Error(), "distinctive-cause-7f3") {
		t.Fatalf("expired read: expired %v, err %v", r.Expired, r.Err)
	}
	seen := newExpiry(0, `"chat catalog refresh" "read expired after 50ms: `, "distinctive-cause-7f3")

	// An error that does not wrap the deadline still counts: the wait decides.
	s = session(nil)
	msg = s.refreshCatalogRead(nil, func(ctx context.Context) (chatstream.Catalog, error) {
		<-ctx.Done()
		return chatstream.Catalog{}, errors.New("signal: killed")
	})
	if r := result(msg); !r.Expired {
		t.Fatalf("a killed bridge was not an expiry: %v", r.Err)
	}
	seen = newExpiry(seen, "read expired after 50ms: ", "signal: killed")

	// A prompt failure is not an expiry and adds no expiry record. It gets
	// the real wait: a slow host must not turn it into an expiry.
	chatCatalogReadWait = old
	s = session(func(_ context.Context, _ controller.Request, streams controller.ClientIO) error {
		_, _ = io.WriteString(streams.Err, "other-cause-9c1\n")
		return &controller.ExitError{Status: 23}
	})
	withoutCatalogTerminalWrites(t, func() { msg = s.refreshCatalogRead(nil, s.readCatalog) })
	if r := result(msg); r.Expired || !strings.Contains(r.Err.Error(), "channel and identity refresh failed") || !strings.Contains(r.Err.Error(), "other-cause-9c1") {
		t.Fatalf("plain failure: expired %v, err %v", r.Expired, r.Err)
	}
	if got := len(expiries()); got != seen {
		t.Fatalf("a plain failure wrote an expiry record: %d -> %d", seen, got)
	}
}
