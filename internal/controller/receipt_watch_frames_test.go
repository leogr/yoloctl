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
	f := s.watchFrame()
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
	// a worker whose outcome is lost. That worker waits for the controller's
	// signal (complete-uncertain-hold), so its status is always the signal's:
	// a worker that exits by itself races that signal for its status.
	for frame, action := range map[string]string{"complete-kill": "complete-kill", "complete-uncertain": "complete-uncertain-hold"} {
		s := evidenceServer(t, "test.evidence", true)
		req := request("test.evidence")
		req.Args = []string{action, "review-sample"}
		_ = invoke(t, s, req, nil, io.Discard, io.Discard)
		frames[frame] = hostFrame(t, s)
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

	// archyAstra (review of e9f8daa2): a request ID reused while the store was
	// unavailable; the earlier record by another box comes back on repair.
	s = storeServer(t)
	req := request("box.start")
	req.Args = []string{"reviewer"}
	if err := os.WriteFile(filepath.Join(s.Receipts.Dir, req.ID+".json"), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := s.beginExecution(req, Principal{}, true)
	if err != nil {
		t.Fatal(err)
	}
	r.State, r.Status, r.Finished = "complete", 7, time.Now().UTC()
	r.EffectPhase, r.Scope = EffectStarted, writes(box("reviewer"))
	r.Completion = &Completion{Status: 7, At: r.Finished}
	if err := s.persistExecution(*r, true); err != nil {
		t.Fatal(err)
	}
	earlier := Receipt{ID: req.ID, Method: "account.import", Principal: Principal{Box: "earlier-operator", Incarnation: "old"}, State: "pending", Started: r.Started.Add(-time.Hour), Generation: "earlier", DiskID: s.DiskID, ProofVersion: documentProofVersion, EffectPhase: EffectWaiting}
	if err := s.Receipts.Save(earlier); err != nil {
		t.Fatal(err)
	}
	if err := s.repairStorage(t.Context()); err != nil {
		t.Fatal(err)
	}
	reused := hostFrame(t, s)
	for i := range reused.Operations {
		if h := reused.Operations[i].Historical; h != nil {
			h.Started = time.Date(2026, 12, 1, 13, 11, 40, 0, time.UTC)
			if !h.Finished.IsZero() {
				h.Finished = h.Started.Add(time.Second)
			}
		}
	}
	frames["reused-id"] = reused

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
