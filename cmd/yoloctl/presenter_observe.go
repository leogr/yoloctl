package main

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/termio"
)

// runObservationEvery is how often a view with Run chips asks again.
var runObservationEvery = 10 * time.Second

// runObservationAllowance is one read's whole allowance: an optional source
// gets a minute, then only its chips say they could not be read.
var runObservationAllowance = time.Minute

// observeState is what a view knows about a Run chip's target.
type observeState int

const (
	observeChecking observeState = iota // no answer yet
	observeFailed                       // the last read did not answer
	observeAnswered
)

// runObservation is one view's controller verdicts for the boxes its Run
// chips name, in one space, one read at a time. Drawing a card only looks up
// what is known (lookup never blocks and asks for nothing); the view reports
// the cards it shows (show), and that set is what is read: at once when it
// gains a name, every 10 s while it holds any, never when it is empty. A
// change wakes the view to draw its cards again.
type runObservation struct {
	ctx    context.Context
	read   func(ctx context.Context, names []string) (runTargetReply, error)
	notify func()

	mu      sync.Mutex
	shown   map[string]bool // the boxes ("" for a list) of the cards on screen
	state   observeState
	stopped bool // the last read failed because the space is not running
	reply   runTargetReply
	started bool
	wake    chan struct{}
}

func newRunObservation(ctx context.Context, read func(context.Context, []string) (runTargetReply, error), notify func()) *runObservation {
	return &runObservation{ctx: ctx, read: read, notify: notify, shown: map[string]bool{}, wake: make(chan struct{}, 1)}
}

// lookup is what is known for box ("" for a space-wide line): its verdict,
// the disk that answered and how much is known. It asks for nothing.
func (o *runObservation) lookup(box string) (runTarget, string, observeState) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.state != observeAnswered {
		return runTarget{Name: box}, "", o.state
	}
	if box == "" {
		return runTarget{}, o.reply.DiskID, observeAnswered
	}
	for _, t := range o.reply.Boxes {
		if t.Name == box {
			return t, o.reply.DiskID, observeAnswered
		}
	}
	return runTarget{Name: box}, "", observeChecking
}

// show sets the boxes of the cards on screen: the next reads ask for them
// and nothing else. A box not yet answered is asked for at once.
func (o *runObservation) show(boxes map[string]bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if maps.Equal(boxes, o.shown) {
		return
	}
	// A card that comes on screen is read at once, also one shown before:
	// what it said then may have changed while it was away.
	fresh := false
	for box := range boxes {
		fresh = fresh || !o.shown[box]
	}
	o.shown = maps.Clone(boxes)
	if !o.started && len(boxes) > 0 {
		o.started = true
		go o.loop()
	}
	if fresh {
		select {
		case o.wake <- struct{}{}:
		default:
		}
	}
}

// current is the boxes on screen, and whether any card is.
func (o *runObservation) current() (names []string, any bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for name := range o.shown {
		any = true
		if name != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, any
}

// readAll asks for names in batches the controller accepts, one at a time,
// all within one allowance; the answers are joined in order.
func (o *runObservation) readAll(names []string) (runTargetReply, error) {
	ctx, cancel := context.WithTimeout(o.ctx, runObservationAllowance)
	defer cancel()
	var all runTargetReply
	for start := 0; start == 0 || start < len(names); start += runTargetBatch {
		reply, err := o.read(ctx, names[start:min(start+runTargetBatch, len(names))])
		if err != nil {
			return runTargetReply{}, err
		}
		if start > 0 && reply.DiskID != all.DiskID {
			return runTargetReply{}, errors.New("the space's disk changed between reads")
		}
		all.DiskID = reply.DiskID
		all.Boxes = append(all.Boxes, reply.Boxes...)
	}
	if all.Boxes == nil {
		all.Boxes = []runTarget{}
	}
	return all, nil
}

func (o *runObservation) loop() {
	ticker := time.NewTicker(runObservationEvery)
	defer ticker.Stop()
	for {
		// This read covers every name asked for so far: a wake already sent
		// for one of them asks for nothing more.
		select {
		case <-o.wake:
		default:
		}
		if names, any := o.current(); any {
			reply, err := o.readAll(names)
			if o.ctx.Err() != nil {
				return
			}
			o.mu.Lock()
			before, beforeState, beforeStopped := o.reply, o.state, o.stopped
			var notRunning controllerSpaceNotRunning
			o.stopped = errors.As(err, &notRunning)
			if err != nil {
				o.state, o.reply = observeFailed, runTargetReply{}
			} else {
				o.state, o.reply = observeAnswered, reply
			}
			changed := o.state != beforeState || o.stopped != beforeStopped || o.reply.DiskID != before.DiskID || !slices.Equal(o.reply.Boxes, before.Boxes)
			o.mu.Unlock()
			if changed && o.notify != nil {
				o.notify()
			}
		}
		select {
		case <-o.ctx.Done():
			return
		case <-o.wake:
		case <-ticker.C:
		}
	}
}

// spaceStopped reports a last read that failed because the space is not
// running (a stopped space is never started for a chip).
func (o *runObservation) spaceStopped() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.stopped
}

// presenterRun is what a view in a host TUI needs to offer ▶ Run: the disk
// its window entered, the observation of its space, and its request
// channel. A view without it (standalone, a box's TUI) keeps Copy.
type presenterRun struct {
	windowSpace, windowDisk string
	obs                     *runObservation
	requests                io.Writer
	gestures                atomic.Uint64
	mu                      sync.Mutex // one request written at a time
}

// newPresenterRun is nil unless this view can offer Run: a request channel
// and the disk of a host TUI window (a box's TUI never gives one).
func newPresenterRun(ctx context.Context, space string, requests *os.File, notify func()) *presenterRun {
	disk := os.Getenv(termio.WindowDiskEnv)
	if requests == nil || space == "" || layout.ValidateIdentity(disk) != nil {
		return nil
	}
	read := func(ctx context.Context, names []string) (runTargetReply, error) {
		boot, err := checkControllerSpace(ctx, space)
		if err != nil {
			return runTargetReply{}, err
		}
		var reply runTargetReply
		err = controllerJSON(ctx, boot, "box.run-target", names, nil, &reply, io.Discard)
		return reply, err
	}
	return &presenterRun{windowSpace: os.Getenv(config.SpaceEnv), windowDisk: disk, obs: newRunObservation(ctx, read, notify), requests: requests}
}

// card adds the Run chip, or the reason there is none, to a card whose line
// is a line of the fixed list for box ("" for a space-wide line). source is
// the disk of what the view shows: Run needs it to be the disk that
// answered, and, for the window's own space, the disk the window entered.
func (r *presenterRun) card(card *markdownview.CommandCard, space, box, source string) {
	where := space
	if box != "" {
		where = space + "/" + box
	}
	// The card's space is its pane's: the window's for chat of that space
	// and a host file, the file's own for a VM Follow of another space.
	if source == "" || space == r.windowSpace && source != r.windowDisk {
		card.Note = "space " + space + " is not on the disk this window opened"
		return
	}
	card.Watch = watchKey(box) // what this card shows is read while it is on screen
	t, disk, state := r.obs.lookup(box)
	switch {
	case state == observeChecking:
		card.Note = where + ": checking…"
		return
	case state == observeFailed && r.obs.spaceStopped():
		card.Note = "space " + space + " is not running"
		return
	case state == observeFailed:
		card.Note = "space " + space + " could not be read"
		return
	case disk != source:
		card.Note = "space " + space + " is on another disk now"
		return
	}
	target := space
	if box != "" {
		switch t.Reason {
		case "":
		case runNoID:
			card.Note = where + " has no ID; a box gets one when it first joins the space's chat"
			return
		case runMissing:
			card.Note = where + " is not declared"
			return
		case runStopped:
			card.Note = where + " is not running"
			return
		case runPrivileged:
			card.Note = where + " is privileged; a chip does not run exec there"
			return
		case runServer:
			card.Note = where + " is the space's chat server"
			return
		default:
			card.Note = where + "'s runtime cannot be verified as confined"
			return
		}
		target = where + " · " + shortBoxID(t.ID)
	}
	extra := markdownview.RunExtra(target, disk, t.ID)
	request := termio.TabRequest{Op: "present", PresentLine: card.Line, PresentDisk: disk, PresentBoxID: t.ID, PresentGesture: 1 << 62}
	if !termio.PresentRequestFits(request) {
		card.Note = "too long to run from here; copy it to run it yourself"
		return
	}
	card.Label = "▶ Run · " + target
	card.Chip = markdownview.Action{Kind: markdownview.IntentRun, Value: card.Line, Extra: extra}
}

// watchKey is the Watch of a Run card for box ("" for a space-wide line);
// shown reads it back.
func watchKey(box string) string { return "box:" + box }

// shown tells the observation which cards are on screen, by the Watch keys
// their cards were drawn with: no line is parsed again here.
func (r *presenterRun) shown(watches []string) {
	boxes := map[string]bool{}
	for _, w := range watches {
		if box, ok := strings.CutPrefix(w, "box:"); ok {
			boxes[box] = true
		}
	}
	r.obs.show(boxes)
}

// activate sends one ▶ Run activation of chip to the TUI, which decides.
func (r *presenterRun) activate(chip markdownview.Action) error {
	_, disk, box := markdownview.RunTarget(chip.Extra)
	req := termio.TabRequest{Op: "present", PresentLine: chip.Value, PresentDisk: disk, PresentBoxID: box, PresentGesture: r.gestures.Add(1)}
	r.mu.Lock()
	defer r.mu.Unlock()
	return termio.WriteTabRequest(r.requests, req)
}
