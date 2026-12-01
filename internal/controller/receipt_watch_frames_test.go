package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var updateActivityFrames = flag.Bool("update-activity-frames", false, "rewrite the activity view's controller frames")

// The activity view's row tests read these frames (internal/activityui):
// every one comes from receipts this controller wrote through its real paths,
// as both plan reviewers' fixtures produced them.
const activityFramesPath = "../activityui/testdata/controller-frames.json"

func hostFrame(t *testing.T, s *Server) ReceiptWatchFrame {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.watchFrame(Principal{})
	fixed := time.Date(2026, 12, 1, 14, 11, 40, 0, time.UTC)
	for i := range f.Operations {
		o := &f.Operations[i]
		o.Started = fixed
		if !o.Finished.IsZero() {
			o.Finished = fixed.Add(time.Second)
		}
		if o.Completion != nil {
			o.Completion.At = fixed.Add(time.Second)
		}
		if o.Recovery != nil {
			o.Recovery.At = fixed.Add(2 * time.Second)
		}
		if o.Observation != nil {
			o.Observation.At = fixed.Add(2 * time.Second)
		}
	}
	return f
}

func TestActivityFramesFromRealReceipts(t *testing.T) {
	frames := map[string]ReceiptWatchFrame{}

	// archyAstra r1: a start whose worker refuses before effect permission.
	s := storeServer(t)
	s.Execute = func(context.Context, Principal, Request, Streams) (int, error) {
		return 2, errors.New("image not found")
	}
	start := request("box.start")
	start.Args = []string{"qa-1"}
	if err := invoke(t, s, start, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("wanted a failed start")
	}
	frames["failed-before-permission"] = hostFrame(t, s)

	// archyAstra2 r2: a worker records exit 3 and dies before replying; and
	// a worker whose outcome is lost.
	for _, action := range []string{"complete-kill", "complete-uncertain"} {
		s := evidenceServer(t, "test.evidence", true)
		req := request("test.evidence")
		req.Args = []string{action, "review-sample"}
		_ = invoke(t, s, req, nil, io.Discard, io.Discard)
		frames[action] = hostFrame(t, s)
	}

	// archyAstra2 r2: one start in preflight, before it asks for permission.
	s = storeServer(t)
	inspecting, finish := make(chan struct{}), make(chan struct{})
	s.Execute = func(ctx context.Context, _ Principal, _ Request, streams Streams) (int, error) {
		close(inspecting)
		<-finish
		return 0, streams.BeginEffects(ctx, scopeIntent(writes(box("ivy"))))
	}
	done := make(chan error, 1)
	go func() { done <- invoke(t, s, request("box.start"), nil, io.Discard, io.Discard) }()
	<-inspecting
	frames["preflight"] = hostFrame(t, s)
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// archyAstra r1: a damaged record makes the history incomplete.
	s = storeServer(t)
	s.mu.Lock()
	_, err := s.beginImageJob("image-review-0123456789")
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Receipts.Dir, "broken-record-0123456789.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	frames["partial-history"] = hostFrame(t, s)

	got, err := json.MarshalIndent(frames, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *updateActivityFrames {
		if err := os.WriteFile(activityFramesPath, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(activityFramesPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, got) {
		t.Fatalf("the controller now writes other frames; rerun with -update-activity-frames and review the activity rows:\n%s", got)
	}
}
