package main

import (
	"context"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/markdownview"
)

const prodDisk = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

// withOther is a dev view's presenter that has read prod from prod's own
// controller.
func withOther(t *testing.T, reply runTargetReply, failed, stopped bool) *presenterRun {
	t.Helper()
	r := answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{}}, nil)
	o := newRunObservation(context.Background(), nil, nil)
	o.started = true
	o.shown = map[string]bool{"review": true, "": true}
	o.state, o.reply, o.stopped = observeAnswered, reply, stopped
	if failed {
		o.state = observeFailed
	}
	r.others = map[string]*runObservation{"prod": o}
	return r
}

// A line naming another space of the window asks first, whatever it is,
// bound to that space's disk (and, for a box, its declaration ID) as its
// own controller answered; an empty running space still has its disk.
func TestOtherSpaceChips(t *testing.T) {
	box := runTargetReply{DiskID: prodDisk, Boxes: []runTarget{{Name: "review", ID: testBoxID, Running: true}}}
	empty := runTargetReply{DiskID: prodDisk, Boxes: []runTarget{}}
	missing := runTargetReply{DiskID: prodDisk, Boxes: []runTarget{{Name: "review", Reason: runMissing}}}
	for _, tc := range []struct {
		name, line string
		r          *presenterRun
		label      string
		note       string
	}{
		{"exec in an ordinary box", "box exec review --space prod -- ls", withOther(t, box, false, false), "⚠ Confirm · prod/review · 4f2a91c0", ""},
		{"box list of an empty space", "box list --space prod", withOther(t, empty, false, false), "⚠ Confirm · prod", ""},
		{"space stop of an empty space", "space stop prod", withOther(t, empty, false, false), "⚠ Confirm · prod", ""},
		{"a missing box", "box start review --space prod", withOther(t, missing, false, false), "", "prod/review is not declared"},
		{"a stopped space", "box list --space prod", withOther(t, empty, true, true), "", "space prod is not running"},
	} {
		card := runCard(t, tc.r, tc.line, testDisk)
		if card.Label != tc.label || tc.note != "" && !strings.Contains(card.Note, tc.note) {
			t.Errorf("%s: %+v", tc.name, card)
			continue
		}
		if tc.label != "" {
			if _, disk, _ := markdownview.RunTarget(card.Chip.Extra); disk != prodDisk {
				t.Errorf("%s: bound to disk %q", tc.name, disk)
			}
			if !strings.Contains(card.Chip.Extra, warnOtherSpace) {
				t.Errorf("%s: no other-space word: %q", tc.name, card.Chip.Extra)
			}
		}
	}
}

// The TUI's decision for another space: the claim names that space, and
// the view's own as its source; a one-click class never fits.
func TestOtherSpaceClaim(t *testing.T) {
	line := "box exec review --space prod -- ls"
	if _, err := presentRunForTUI(line, "dev", prodDisk, testBoxID, controller.PresentRun, nil); err == nil {
		t.Fatal("one click on another space")
	}
	d, err := presentRunForTUI(line, "dev", prodDisk, testBoxID, controller.PresentConfirm, []string{warnOtherSpace})
	if err != nil || d.Space != "prod" {
		t.Fatal(d, err)
	}
	c, err := decodePresent(strings.TrimPrefix(d.Env, presentEnv+"="))
	if err != nil || c.Space != "prod" || c.Source != "dev" || c.DiskID != prodDisk {
		t.Fatalf("%+v %v", c, err)
	}
	previous := presented
	t.Cleanup(func() { presented = previous })
	presented = &c
	if err := checkPresentedCommand(newClientRootCmd(), strings.Fields(line)); err != nil {
		t.Fatal("the tab refused its own line:", err)
	}
	req := controller.Request{Method: "box.exec", Space: "prod", Args: []string{"review", "ls"}, Dash: 1, Flags: map[string][]string{"space": {"prod"}}}
	if err := presentRequest(&req, controllerTarget{Space: "prod", DiskID: prodDisk}); err != nil {
		t.Fatal(err)
	}
	if err := admitPresentedRequest(req, prodDisk); err != nil {
		t.Fatal("admission:", err)
	}
	// Under the lock: an ordinary box confirmed only for another space runs.
	if err := presentedConfirmRefusal("prod", "box.exec", nil, runTarget{Name: "review", ID: testBoxID, Running: true}, req.Present); err != nil {
		t.Fatal(err)
	}
	if err := presentedConfirmRefusal("prod", "box.exec", nil, runTarget{Name: "review", ID: testBoxID, Running: true, Privileged: true}, req.Present); err == nil {
		t.Fatal("a box that became privileged ran")
	}
}
