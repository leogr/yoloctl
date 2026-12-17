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
	// others are the observations of other spaces of the window, by space,
	// made at their first card (observation); ctx and notify are theirs.
	others   map[string]*runObservation
	ctx      context.Context
	notify   func()
	requests io.Writer
	gestures atomic.Uint64
	mu       sync.Mutex // guards confirmGesture and the queue
	// confirmGestures maps the nth ⚠ Confirm activation (as the view counts
	// them) to its count on the wire, kept until withdrawn: the host may
	// still show the oldest. confirmCount counts.
	confirmGestures map[int]uint64
	confirmCount    int
	// queue holds requests claimed by the view, in the order it claimed
	// them, for the one writer (writeLoop): an activation and its
	// withdrawal reach the TUI in that order whenever their callbacks run.
	queue  []presentWrite
	signal chan struct{}
	start  sync.Once
}

// presentWrite is one claimed request and where its outcome goes.
type presentWrite struct {
	req  termio.TabRequest
	done chan error
}

// newPresenterRun is nil unless this view can offer Run: a request channel
// and the disk of a host TUI window (a box's TUI never gives one).
func newPresenterRun(ctx context.Context, space string, requests *os.File, notify func()) *presenterRun {
	disk := os.Getenv(termio.WindowDiskEnv)
	if requests == nil || space == "" || layout.ValidateIdentity(disk) != nil {
		return nil
	}
	return &presenterRun{windowSpace: os.Getenv(config.SpaceEnv), windowDisk: disk, obs: newRunObservation(ctx, spaceRunTargetRead(space), notify), requests: requests, ctx: ctx, notify: notify}
}

// card adds the Run chip, or the reason there is none, to a card whose line
// is a line of the fixed list for box ("" for a space-wide line). source is
// the disk of what the view shows: Run needs it to be the disk that
// answered, and, for the window's own space, the disk the window entered.
func (r *presenterRun) card(card *markdownview.CommandCard, space string, line presentedLine, source string) {
	box := line.box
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
	if hostWide(line.method, line.flags) {
		// space list, box list --all-spaces: no target space to read. The
		// source checks above stand; the claim names the view's disk.
		warning := lineWarning(line, runTarget{})
		extra := markdownview.ConfirmExtra("every space on this host", source, "", strings.Join(warning, ","))
		card.Label = "⚠ Confirm · every space on this host"
		card.Chip = markdownview.Action{Kind: markdownview.IntentRun, Value: card.Line, Extra: extra}
		return
	}
	obs := r.obs
	if line.other {
		// The view's own space must still be on the disk of what it shows
		// (a VM Follow of a third space), checked apart from the target.
		if _, own, state := r.obs.lookup(""); state != observeAnswered || own != source {
			card.Watch = watchKey("")
			card.Note = "space " + space + " is not on the disk this view shows"
			if state == observeChecking {
				card.Note = space + ": checking…"
			}
			return
		}
		// Another space of the window: read from its own controller (a
		// stopped space is never started), bound to that space's disk.
		space, where = line.space, line.space
		if box != "" {
			where = space + "/" + box
		}
		obs = r.observation(space)
		card.Watch = otherWatchKey(space, box)
	} else {
		card.Watch = watchKey(box) // what this card shows is read while it is on screen
	}
	t, disk, state := obs.lookup(box)
	switch {
	case state == observeChecking:
		card.Note = where + ": checking…"
		return
	case state == observeFailed && obs.spaceStopped():
		card.Note = "space " + space + " is not running"
		return
	case state == observeFailed:
		card.Note = "space " + space + " could not be read"
		return
	case !line.other && disk != source, line.other && space == r.windowSpace && disk != r.windowDisk:
		card.Note = "space " + space + " is on another disk now"
		return
	}
	target := space
	var warning []string
	if box != "" {
		switch {
		case t.Reason == runMissing:
			card.Note = where + " is not declared"
			return
		case t.Reason == runNoID && !canPresentBoxByName(line.method):
			card.Note = where + " has no ID; a box gets one when it first joins the space's chat"
			return
		case t.ChatMove != "" && line.method != "box.stop" && !readLines[line.method]:
			// The old server box of a room that still has to move: only
			// its stop and named reads stay; the rest names the remedy.
			card.Note = t.ChatMove
			return
		case line.line.confirm:
			// destroy, recreate, cache clear, box cp: always asked, stopped
			// or not (each command keeps its own refusals).
			warning = lineWarning(line, t)
		case readLines[line.method]:
			// The named reads are one click on any declared box.
		case lifecycleLines[line.method] && launches(line.method) && t.Unverified:
			card.Note = where + "'s runtime cannot be verified as confined"
			return
		case lifecycleLines[line.method]:
			// start, stop, restart: stopped or running; asked first only
			// for the chat server or a privileged box's launch. Each
			// command keeps its own refusals and remedies.
			warning = presentWarning(line.method, line.flags, t)
		case t.Reason == "":
		case t.Reason == runStopped:
			card.Note = where + " is not running"
			return
		case t.Reason == runUnverified:
			card.Note = where + "'s runtime cannot be verified as confined"
			return
		case line.method == "box.attach":
			card.Note = where + " is privileged or the chat server; a chip does not attach there"
			return
		default:
			// exec in a privileged box or the chat server: asked first. A
			// verdict whose facts name no loss is never one click.
			if warning = presentWarning(line.method, line.flags, t); len(warning) == 0 {
				card.Note = where + " is privileged or the chat server; a chip does not run exec there"
				return
			}
		}
		target = where
		if t.ID != "" {
			target = where + " · " + shortBoxID(t.ID)
		}
	} else {
		// A space-wide line: its warning comes from its flags alone.
		warning = lineWarning(line, runTarget{})
		if hostWide(line.method, line.flags) {
			target = "every space on this host"
		}
	}
	if line.other && !slices.Contains(warning, warnOtherSpace) {
		warning = append(warning, warnOtherSpace) // another space always asks first
	}
	extra, class := markdownview.RunExtra(target, disk, t.ID), termio.PresentRun
	if len(warning) > 0 {
		extra, class = markdownview.ConfirmExtra(target, disk, t.ID, strings.Join(warning, ",")), termio.PresentConfirm
	}
	request := termio.TabRequest{Op: "present", PresentLine: card.Line, PresentDisk: disk, PresentBoxID: t.ID, PresentGesture: 1 << 62}
	if line.other {
		extra = markdownview.OtherSpaceExtra(target, disk, t.ID, strings.Join(warning, ","), source)
		request.PresentSourceDisk = source
	}
	if class == termio.PresentConfirm {
		request.PresentClass, request.PresentWarning = class, strings.Join(warning, ",")
	}
	if !termio.PresentRequestFits(request) {
		card.Note = "too long to run from here; copy it to run it yourself"
		return
	}
	card.Label = "▶ Run · " + target
	if class == termio.PresentConfirm {
		card.Label = "⚠ Confirm · " + target
	}
	card.Chip = markdownview.Action{Kind: markdownview.IntentRun, Value: card.Line, Extra: extra}
}

// watchKey is the Watch of a Run card for box ("" for a space-wide line);
// shown reads it back.
func watchKey(box string) string { return "box:" + box }

// otherWatchKey is the Watch of a card for box ("" for a space-wide line)
// in another space of the window.
func otherWatchKey(space, box string) string { return "at:" + space + "/" + box }

// observation is the observation of another space of the window, made at
// its first card: its own reads, on that space's controller.
func (r *presenterRun) observation(space string) *runObservation {
	r.mu.Lock()
	defer r.mu.Unlock()
	if o := r.others[space]; o != nil {
		return o
	}
	if r.others == nil {
		r.others = map[string]*runObservation{}
	}
	o := newRunObservation(r.ctx, spaceRunTargetRead(space), r.notify)
	r.others[space] = o
	return o
}

// spaceRunTargetRead reads box.run-target from space's own controller; it
// never boots its VM.
func spaceRunTargetRead(space string) func(context.Context, []string) (runTargetReply, error) {
	return func(ctx context.Context, names []string) (runTargetReply, error) {
		boot, err := checkControllerSpace(ctx, space)
		if err != nil {
			return runTargetReply{}, err
		}
		var reply runTargetReply
		err = controllerJSON(ctx, boot, "box.run-target", names, nil, &reply, io.Discard)
		return reply, err
	}
}

// shown tells the observation which cards are on screen, by the Watch keys
// their cards were drawn with: no line is parsed again here.
func (r *presenterRun) shown(watches []string) {
	boxes, others := map[string]bool{}, map[string]map[string]bool{}
	for _, w := range watches {
		if box, ok := strings.CutPrefix(w, "box:"); ok {
			boxes[box] = true
		} else if at, ok := strings.CutPrefix(w, "at:"); ok {
			if space, box, ok := strings.Cut(at, "/"); ok {
				if others[space] == nil {
					others[space] = map[string]bool{}
				}
				others[space][box] = true
			}
		}
	}
	if len(others) > 0 {
		boxes[""] = true // another space's card also checks the view's own disk
	}
	r.obs.show(boxes)
	r.mu.Lock()
	known := maps.Clone(r.others)
	r.mu.Unlock()
	for space, o := range known {
		o.show(others[space]) // nil: none of its cards are on screen now
	}
	for space, shown := range others {
		if known[space] == nil {
			r.observation(space).show(shown)
		}
	}
}

// activate sends one ▶ Run activation of chip to the TUI, which decides.
func (r *presenterRun) activate(chip markdownview.Action) error { return r.claim(chip)() }

// claim numbers one activation now, when the view accepts the click, and
// queues its request; the returned wait reports the write. A ⚠ Confirm's
// count is the one a later withdrawal names.
func (r *presenterRun) claim(chip markdownview.Action) func() error {
	_, disk, box := markdownview.RunTarget(chip.Extra)
	req := termio.TabRequest{Op: "present", PresentLine: chip.Value, PresentDisk: disk, PresentBoxID: box, PresentGesture: r.gestures.Add(1), PresentSourceDisk: markdownview.RunSourceDisk(chip.Extra)}
	if warning, confirm := markdownview.RunConfirm(chip.Extra); confirm {
		req.PresentClass, req.PresentWarning = termio.PresentConfirm, warning
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if req.PresentClass == termio.PresentConfirm {
		// The popup a withdrawal of this nth Confirm closes.
		r.confirmCount++
		if r.confirmGestures == nil {
			r.confirmGestures = map[int]uint64{}
		}
		r.confirmGestures[r.confirmCount] = req.PresentGesture
	}
	return r.enqueueLocked(req)
}

// claimWithdraw closes the TUI's popup for this view's nth ⚠ Confirm
// activation (its card was edited or removed, or its target changed),
// binding the withdrawal to that activation now and queueing it after it.
// The TUI matches the view session and the count, so a stale one does
// nothing.
func (r *presenterRun) claimWithdraw(n int) func() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	g := r.confirmGestures[n]
	delete(r.confirmGestures, n)
	if g == 0 {
		return func() error { return nil }
	}
	return r.enqueueLocked(termio.TabRequest{Op: "present-withdraw", PresentGesture: g})
}

func (r *presenterRun) enqueueLocked(req termio.TabRequest) func() error {
	r.start.Do(func() {
		r.signal = make(chan struct{}, 1)
		go r.writeLoop()
	})
	w := presentWrite{req: req, done: make(chan error, 1)}
	r.queue = append(r.queue, w)
	select {
	case r.signal <- struct{}{}:
	default:
	}
	var once sync.Once
	var err error
	return func() error {
		once.Do(func() { err = <-w.done })
		return err
	}
}

// writeLoop writes the queued requests one at a time, in queue order.
func (r *presenterRun) writeLoop() {
	for range r.signal {
		for {
			r.mu.Lock()
			if len(r.queue) == 0 {
				r.mu.Unlock()
				break
			}
			w := r.queue[0]
			r.queue = r.queue[1:]
			r.mu.Unlock()
			w.done <- termio.WriteTabRequest(r.requests, w.req)
		}
	}
}
