package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

// A card back on screen is read at once: it fails without that, passes
// once a card coming on an empty screen is read at once. A card leaves the screen
// while no other card is shown (so nothing is read), its box stops, and the
// card comes back. What does the card say, and is the box read at once?
// The 10 s tick is set to an hour, so only reads asked "at once" happen.
func TestRunCardBackIsReadAtOnce(t *testing.T) {
	previous := runObservationEvery
	t.Cleanup(func() { runObservationEvery = previous })
	runObservationEvery = time.Hour
	var mu sync.Mutex
	reason, reads := "", 0
	redraws := make(chan struct{}, 16)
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
	}, func() { redraws <- struct{}{} })
	count := func() int { mu.Lock(); defer mu.Unlock(); return reads }

	o.show(map[string]bool{"review": true})
	select {
	case <-redraws:
	case <-time.After(10 * time.Second):
		t.Fatal("fixture: the first read never came")
	}
	first, _, _ := o.lookup("review")
	before := count()
	o.show(map[string]bool{}) // scrolled away: no card on screen, nothing is read
	mu.Lock()
	reason = runStopped // the box stops meanwhile
	mu.Unlock()
	o.show(map[string]bool{"review": true}) // the card is back on screen
	atOnce, _, state := o.lookup("review")
	// The read count advances before the observer publishes the new reply.
	select {
	case <-redraws:
	case <-time.After(2 * time.Second):
		t.Fatal("the returning card did not redraw")
	}
	later, _, _ := o.lookup("review")
	if count() == before || later.Reason != runStopped {
		t.Fatalf("a card back on an empty screen: answered %v with reason %q at once, %d reads within 2 s, then reason %q; want one read at once and %q (first shown: %q)",
			state == observeAnswered, atOnce.Reason, count()-before, later.Reason, runStopped, first.Reason)
	}
}
