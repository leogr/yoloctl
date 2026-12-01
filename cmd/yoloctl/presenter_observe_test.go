package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/termio"
)

// answeredRun is a presenterRun on window dev/testDisk whose observation
// has already answered reply (or failed with err).
func answeredRun(reply runTargetReply, err error) *presenterRun {
	o := newRunObservation(context.Background(), nil, nil)
	o.started = true
	o.shown = map[string]bool{"review": true, "": true}
	if err != nil {
		o.state = observeFailed
	} else {
		o.state, o.reply = observeAnswered, reply
	}
	return &presenterRun{windowSpace: "dev", windowDisk: testDisk, obs: o}
}

func stoppedRun() *presenterRun {
	r := answeredRun(runTargetReply{}, errors.New("stopped"))
	r.obs.stopped = true
	return r
}

func runCard(t *testing.T, r *presenterRun, line, source string) markdownview.CommandCard {
	t.Helper()
	v := presenterView{root: newClientRootCmd(), space: "dev", run: r}
	card, ok := v.commandsAt(source)(markdownview.CommandFence{Argv: strings.Fields(line)})
	if !ok {
		t.Fatal("no card for", line)
	}
	return card
}

func TestRunChipShowsTheBoxItRunsOn(t *testing.T) {
	exec := "box exec review -- git status --short"
	ok := runTargetReply{DiskID: testDisk, Boxes: []runTarget{{Name: "review", ID: testBoxID}}}
	card := runCard(t, answeredRun(ok, nil), exec, testDisk)
	if card.Watch != watchKey("review") || card.Label != "▶ Run · dev/review · 4f2a91c0" || card.Chip.Kind != markdownview.IntentRun || card.Chip.Value != "box exec review --space dev -- git status --short" || card.Note != "" {
		t.Fatalf("%+v", card)
	}
	if target, disk, box := markdownview.RunTarget(card.Chip.Extra); target != "dev/review · 4f2a91c0" || disk != testDisk || box != testBoxID {
		t.Fatal("binding", target, disk, box)
	}
	list := runCard(t, answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}, nil), "box list", testDisk)
	if list.Label != "▶ Run · dev" || list.Chip.Value != "box list --space dev" {
		t.Fatalf("an empty space's box list: %+v", list)
	}
	if typed := runCard(t, answeredRun(ok, nil), "box copy review other", testDisk); typed.Chip.Kind != markdownview.IntentNone || typed.Note != "" {
		t.Fatalf("a command off the list: %+v", typed)
	}
}

// Every reason a card offers Copy only, each in its own words.
func TestRunChipNotes(t *testing.T) {
	exec := "box exec review -- ls"
	verdict := func(reason string) runTargetReply {
		return runTargetReply{DiskID: testDisk, Boxes: []runTarget{{Name: "review", ID: testBoxID, Reason: reason}}}
	}
	for name, tc := range map[string]struct {
		run    *presenterRun
		line   string
		source string
		want   string
	}{
		"checking":               {&presenterRun{windowSpace: "dev", windowDisk: testDisk, obs: &runObservation{shown: map[string]bool{}, started: true, wake: make(chan struct{}, 1)}}, exec, testDisk, "dev/review: checking…"},
		"no answer":              {answeredRun(runTargetReply{}, errors.New("timeout")), exec, testDisk, "space dev could not be read"},
		"space stopped":          {stoppedRun(), exec, testDisk, "space dev is not running"},
		"answer from another":    {answeredRun(runTargetReply{DiskID: otherID, Boxes: []runTarget{{Name: "review", ID: testBoxID}}}, nil), exec, testDisk, "on another disk now"},
		"list from another disk": {answeredRun(runTargetReply{DiskID: otherID, Boxes: []runTarget{}}, nil), "box list", testDisk, "on another disk now"},
		"source on another disk": {answeredRun(verdict(""), nil), exec, otherID, "not on the disk this window opened"},
		"source disk unknown":    {answeredRun(verdict(""), nil), exec, "", "not on the disk this window opened"},
		"another space":          {answeredRun(verdict(""), nil), "box exec review --space prod -- ls", testDisk, "prod/review: checking"}, // another space: read from its own controller
		"no ID":                  {answeredRun(verdict(runNoID), nil), exec, testDisk, "has no ID; a box gets one when it first joins the space's chat"},
		"not declared":           {answeredRun(verdict(runMissing), nil), exec, testDisk, "dev/review is not declared"},
		"stopped":                {answeredRun(verdict(runStopped), nil), exec, testDisk, "dev/review is not running"},
		"privileged, no facts":   {answeredRun(verdict(runPrivileged), nil), exec, testDisk, "dev/review is privileged or the chat server"},
		"chat server, no facts":  {answeredRun(verdict(runServer), nil), exec, testDisk, "dev/review is privileged or the chat server"},
		"runtime unverified":     {answeredRun(verdict(runUnverified), nil), exec, testDisk, "cannot be verified as confined"},
		"too long":               {answeredRun(verdict(""), nil), "box exec review -- echo " + strings.Repeat("x", 900), testDisk, "too long to run from here"},
	} {
		card := runCard(t, tc.run, tc.line, tc.source)
		if card.Chip.Kind != markdownview.IntentNone || !strings.Contains(card.Note, tc.want) || tc.want == "" && card.Note != "" {
			t.Errorf("%s: %+v", name, card)
		}
		// A card from another disk than the window's asks for nothing.
		if strings.HasPrefix(name, "source") && card.Watch != "" {
			t.Errorf("%s: watches %q", name, card.Watch)
		}
	}
}

// A pane of another space (a VM Follow of trial in a dev window) runs its
// own space's commands on its own disk; a line naming the window's space
// there stays Copy.
func TestRunChipInAPaneOfAnotherSpace(t *testing.T) {
	r := answeredRun(runTargetReply{DiskID: otherID, Boxes: []runTarget{{Name: "review", ID: testBoxID}}}, nil)
	v := presenterView{root: newClientRootCmd(), space: "trial", run: r}
	for _, tc := range []struct {
		line string
		run  bool
	}{
		{"box list", true},
		{"box exec review -- ls", true},
		{"box list --space dev", false},
		{"box exec review --space dev -- ls", false},
	} {
		card, ok := v.commandsAt(otherID)(markdownview.CommandFence{Argv: strings.Fields(tc.line)})
		if !ok || (card.Chip.Kind == markdownview.IntentRun) != tc.run {
			t.Errorf("trial pane in a dev window: %q, want Run=%v; %+v", tc.line, tc.run, card)
		}
	}
	// The same pane with an answer from another disk than its file's: Copy.
	if card, _ := v.commandsAt(testDisk)(markdownview.CommandFence{Argv: []string{"box", "list"}}); card.Chip.Kind != markdownview.IntentNone {
		t.Errorf("a D1 document with a D2 answer offered Run: %+v", card)
	}
}

// The reads: one at a time, the first at once, a new name at once, each
// change redrawing the cards; an unchanged answer redraws nothing.
func TestRunObservationReadsAndRedraws(t *testing.T) {
	previous := runObservationEvery
	t.Cleanup(func() { runObservationEvery = previous })
	runObservationEvery = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var mu sync.Mutex
	var asked [][]string
	redraws := make(chan struct{}, 8)
	o := newRunObservation(ctx, func(_ context.Context, names []string) (runTargetReply, error) {
		mu.Lock()
		asked = append(asked, names)
		mu.Unlock()
		reply := runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}
		for _, n := range names {
			reply.Boxes = append(reply.Boxes, runTarget{Name: n, ID: testBoxID})
		}
		return reply, nil
	}, func() { redraws <- struct{}{} })
	if _, _, state := o.lookup(""); state != observeChecking {
		t.Fatal("answered before any read")
	}
	o.show(map[string]bool{"": true})
	waitRedraw(t, redraws)
	if _, disk, state := o.lookup(""); state != observeAnswered || disk != testDisk {
		t.Fatal("the space-wide answer", disk, state)
	}
	if _, _, state := o.lookup("review"); state != observeChecking {
		t.Fatal("a new name was answered without a read")
	}
	o.show(map[string]bool{"": true, "review": true})
	waitRedraw(t, redraws)
	if v, _, state := o.lookup("review"); state != observeAnswered || v.ID != testBoxID {
		t.Fatal("the box's answer", v, state)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != 2 || len(asked[0]) != 0 || len(asked[1]) != 1 || asked[1][0] != "review" {
		t.Fatal("reads", asked)
	}
}

func waitRedraw(t *testing.T, redraws chan struct{}) {
	t.Helper()
	select {
	case <-redraws:
	case <-time.After(5 * time.Second):
		t.Fatal("no redraw")
	}
}

// A read gets its own minute: a slow but healthy answer is used.
func TestRunObservationAllowsAMinute(t *testing.T) {
	if runObservationAllowance != time.Minute {
		t.Fatal("allowance", runObservationAllowance)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	redraws := make(chan struct{}, 1)
	o := newRunObservation(ctx, func(ctx context.Context, _ []string) (runTargetReply, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 50*time.Second {
			return runTargetReply{}, errors.New("cut short")
		}
		return runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}, nil
	}, func() { redraws <- struct{}{} })
	o.show(map[string]bool{"": true})
	waitRedraw(t, redraws)
	if _, _, state := o.lookup(""); state != observeAnswered {
		t.Fatal("the read was cut short")
	}
}

func TestRunActivationSendsOneRequestPerClick(t *testing.T) {
	var buf bytes.Buffer
	r := &presenterRun{requests: &buf}
	chip := markdownview.Action{Kind: markdownview.IntentRun, Value: "box exec review --space dev -- ls", Extra: markdownview.RunExtra("dev/review · 4f2a91c0", testDisk, testBoxID)}
	for range 2 {
		if err := r.activate(chip); err != nil {
			t.Fatal(err)
		}
	}
	var got []termio.TabRequest
	if err := termio.ReadTabRequests(&buf, func(req termio.TabRequest) { got = append(got, req) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].PresentGesture != 1 || got[1].PresentGesture != 2 {
		t.Fatal("gestures", got)
	}
	for _, req := range got {
		if req.ValidatePresent() != nil || req.PresentLine != chip.Value || req.PresentDisk != testDisk || req.PresentBoxID != testBoxID {
			t.Fatal("request", req)
		}
	}
}

func TestPresentRunForTUIParsesAgain(t *testing.T) {
	d, err := presentRunForTUI("box exec review --space dev -- git status", "dev", testDisk, testBoxID, "run", nil)
	argv, env := d.Argv, d.Env
	if err != nil || strings.Join(argv, " ") != "box exec review --space dev -- git status" {
		t.Fatal(argv, err)
	}
	claim, err := decodePresent(strings.TrimPrefix(env, presentEnv+"="))
	if err != nil || !reflect.DeepEqual(claim, presentClaim{Class: "run", Space: "dev", DiskID: testDisk, BoxID: testBoxID}) {
		t.Fatal(env, err)
	}
	for _, tc := range []struct{ line, box string }{
		{"box exec review --space dev -- git status; rm -rf /", testBoxID},
		{"box exec review --space dev -- echo \"$HOME\"", testBoxID},
		{"box exec review --space dev -- ls", ""},
		{"box list --space dev", testBoxID},
		{"box destroy review --space dev", testBoxID},
		{"box exec review --space prod -- ls", testBoxID},
	} {
		if _, err := presentRunForTUI(tc.line, "dev", testDisk, tc.box, "run", nil); err == nil {
			t.Errorf("%q with box %q was accepted", tc.line, tc.box)
		}
	}
}

// A read refused because the space is not running is told apart from one
// that did not answer; nothing starts the space.
func TestRunObservationKnowsAStoppedSpace(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	redraws := make(chan struct{}, 1)
	o := newRunObservation(ctx, func(context.Context, []string) (runTargetReply, error) {
		return runTargetReply{}, asUserError(controllerSpaceNotRunning{space: "dev", stopped: true})
	}, func() { redraws <- struct{}{} })
	o.show(map[string]bool{"": true})
	waitRedraw(t, redraws)
	if _, _, state := o.lookup(""); state != observeFailed || !o.spaceStopped() {
		t.Fatal("a stopped space read as", state, o.spaceStopped())
	}
}

// A view whose cards on screen change: what is read follows what is shown.
func TestRunObservationReadsWhatIsDrawn(t *testing.T) {
	previous := runObservationEvery
	t.Cleanup(func() { runObservationEvery = previous })
	runObservationEvery = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var mu sync.Mutex
	var asked [][]string
	drawn := make([]string, 0, 65)
	for i := range 65 {
		drawn = append(drawn, fmt.Sprintf("review-%d", i))
	}
	var o *runObservation
	redraw := func() {
		mu.Lock()
		cards := slices.Clone(drawn)
		mu.Unlock()
		shown := map[string]bool{}
		for _, name := range cards {
			shown[name] = true
		}
		o.show(shown)
	}
	redraws := make(chan struct{}, 64)
	o = newRunObservation(ctx, func(_ context.Context, names []string) (runTargetReply, error) {
		mu.Lock()
		asked = append(asked, names)
		mu.Unlock()
		if len(names) > runTargetBatch {
			return runTargetReply{}, errors.New("the worker refuses more than 64 names")
		}
		reply := runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}
		for _, n := range names {
			reply.Boxes = append(reply.Boxes, runTarget{Name: n, ID: testBoxID})
		}
		return reply, nil
	}, func() { redraws <- struct{}{} })
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	// 65 boxes on screen: read in batches the worker takes, all answered.
	redraw()
	waitFor("65 boxes were never answered", func() bool {
		v, _, state := o.lookup("review-64")
		return state == observeAnswered && v.ID == testBoxID
	})
	// Now only a box list is on screen: it reads with no names.
	mu.Lock()
	drawn = []string{""}
	mu.Unlock()
	mu.Lock()
	before := len(asked)
	mu.Unlock()
	redraw()
	waitFor("a list alone still reads old boxes", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(asked) > before && len(asked[len(asked)-1]) == 0
	})
	if _, disk, state := o.lookup(""); state != observeAnswered || disk != testDisk {
		t.Fatal("the list lost its disk", disk, state)
	}
	mu.Lock()
	for _, names := range asked {
		if len(names) > runTargetBatch {
			t.Fatal("a read was too large", len(names))
		}
	}
	mu.Unlock()
	// Nothing on screen: the reads stop.
	mu.Lock()
	drawn = nil
	mu.Unlock()
	redraw()
	time.Sleep(20 * time.Millisecond) // a read under way ends
	mu.Lock()
	n := len(asked)
	mu.Unlock()
	time.Sleep(50 * time.Millisecond) // ten ticks
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != n {
		t.Fatal("a view with no Run card keeps reading", len(asked)-n)
	}
}

// The views' report reaches the reader: a Run card's key asks for its box (a
// list's for the disk alone), any other key asks for nothing.
func TestRunShownAsksForTheReportedBoxes(t *testing.T) {
	o := newRunObservation(t.Context(), func(context.Context, []string) (runTargetReply, error) {
		return runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}, nil
	}, nil)
	r := &presenterRun{obs: o}
	r.shown([]string{watchKey("review"), watchKey(""), "follow --space dev -- a.md", ""})
	names, any := o.current()
	if !any || !slices.Equal(names, []string{"review"}) || !o.shown[""] || len(o.shown) != 2 {
		t.Fatalf("asked for %v (any %v), shown %v", names, any, o.shown)
	}
	r.shown(nil)
	if _, any := o.current(); any {
		t.Fatal("an empty report still asks")
	}
}
