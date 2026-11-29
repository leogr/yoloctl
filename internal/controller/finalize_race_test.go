package controller

import (
	"context"
	"net"
	"runtime"
	"testing"
)

// A lost image publication reply clears the recorded completion under the
// controller mutex: the live receipt is read under it by other connections
// (operation views, holds, flushes). The race detector catches an unlocked
// write; without it the test still checks the persisted outcome.
func TestImagePublicationFailureClearsCompletionUnderTheLock(t *testing.T) {
	s := storeServer(t)
	s.Operations["box.start"] = Operation{Mutates: true, EffectGated: true, Footprint: FootprintImages}
	backend := &imageServiceFixture{jobBackend: &jobBackend{started: make(chan ImagePhase, 1), release: make(chan struct{}, 1)}}
	backend.release <- struct{}{}
	var err error
	s.Images, err = NewImageJobs(t.Context(), s, backend, "vm", 2)
	if err != nil {
		t.Fatal(err)
	}
	target := Resource{Kind: ResourceImages, Name: "local/test:result"}
	s.Execute = func(ctx context.Context, _ Principal, _ Request, streams Streams) (int, error) {
		reply, err := streams.Image(ctx, ImageRequest{Action: "acquire", Recipe: recipe("a")})
		if err != nil {
			return 2, nil
		}
		if err := streams.BeginEffects(ctx, EffectIntent{Scope: &Scope{Writes: []Resource{target}}}); err != nil {
			return 2, err
		}
		_, _ = streams.Image(ctx, ImageRequest{Action: "publish", JobID: reply.Pin.JobID, Reference: target.Name})
		_ = streams.RecordEvidence.CompleteEffects(ctx, 0)
		return 0, nil
	}
	stop := make(chan struct{})
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			s.mu.Lock()
			_, _ = s.operationViews()
			s.mu.Unlock()
			runtime.Gosched()
		}
	}()
	server, client := net.Pipe()
	done := make(chan struct{})
	go func() { defer close(done); s.ServeConn(t.Context(), server, Principal{}) }()
	id := "finalize-race-request-01"
	_ = Call(t.Context(), client, s.Hello, Request{ID: id, Method: "box.start", Space: s.Hello.Space, Dash: -1}, ClientIO{})
	_ = client.Close()
	take(t, done)
	close(stop)
	<-readerDone
	r, err := s.Receipts.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != "interrupted" || r.Completion != nil {
		t.Fatalf("a lost publication reply kept the recorded completion: %+v", r)
	}
}
