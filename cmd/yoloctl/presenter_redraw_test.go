package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

// The cards are
// drawn again only when an answer changed. Five reads with the same answer
// redraw once (the first answer); a changed answer redraws once more.
func TestRunSameAnswerDoesNotRedraw(t *testing.T) {
	previous := runObservationEvery
	t.Cleanup(func() { runObservationEvery = previous })
	runObservationEvery = 5 * time.Millisecond
	var mu sync.Mutex
	reason, reads, redraws := "", 0, 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := newRunObservation(ctx, func(_ context.Context, names []string) (runTargetReply, error) {
		mu.Lock()
		defer mu.Unlock()
		reads++
		reply := runTargetReply{DiskID: "d1"}
		for _, n := range names {
			reply.Boxes = append(reply.Boxes, runTarget{Name: n, ID: "id-" + n, Reason: reason})
		}
		return reply, nil
	}, func() { mu.Lock(); redraws++; mu.Unlock() })
	waitReads := func(n int) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			mu.Lock()
			got := reads
			mu.Unlock()
			if got >= n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("fixture: %d reads, want %d", got, n)
			}
			time.Sleep(time.Millisecond)
		}
	}
	o.show(map[string]bool{"review": true})
	waitReads(6)
	mu.Lock()
	same := redraws
	base := reads
	reason = runStopped
	mu.Unlock()
	if same != 1 {
		t.Fatalf("%d reads with the same answer redrew the cards %d times, want once", base, same)
	}
	waitReads(base + 6)
	mu.Lock()
	defer mu.Unlock()
	if redraws != 2 {
		t.Fatalf("after the answer changed once the cards were redrawn %d times in all, want 2", redraws)
	}
}
