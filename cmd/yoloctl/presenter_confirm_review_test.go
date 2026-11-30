// archyAstra's and archyAstra2's review fixtures for B2b-2a r1, kept as
// regression tests.

package main

import (
	"bytes"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/termio"
)

func TestConfirmReview2UnknownExecTargetHasNoChip(t *testing.T) {
	for _, tc := range []struct {
		name               string
		privileged, server bool
	}{{"ordinary", false, false}, {"privileged declaration", true, false}, {"server reservation", false, true}, {"both", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			// A running legacy target whose inspection does not report its privilege.
			d := confinedDetails()
			d.Privileged = nil
			if got := agentbox.ClassifyRuntime(d); got.Mode != agentbox.RuntimeModeUnknown {
				t.Fatalf("control: %+v", got)
			}
			var room *managedchat.Room
			if tc.server {
				room = &managedchat.Room{Server: managedchat.Box{Name: "review"}}
			}
			v := verdictRunTarget(declared(testBoxID, tc.privileged), room, d)
			r := answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{v}}, nil)
			card := runCard(t, r, "box exec review --space dev -- date", testDisk)
			if card.Chip.Kind != markdownview.IntentNone {
				t.Errorf("unknown runtime offered %q; expected Copy only", card.Label)
			}
			if tc.privileged || tc.server {
				p := &controller.Present{Class: controller.PresentConfirm, BoxID: testBoxID, Warning: presentWarning("box.exec", nil, v)}
				if err := presentedConfirmRefusal("dev", "box.exec", nil, v, p); err == nil {
					t.Error("expected the pre-effect check to refuse the unknown runtime")
				}
			}
		})
	}
}

// The view creates an activation command and then a withdrawal command on a
// later model update. Bubble Tea may execute the two commands in either order.
func TestConfirmReview2WithdrawHandlesDelayedWriter(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		var buf syncBuffer
		r := &presenterRun{requests: &buf}
		a := markdownview.Action{Kind: markdownview.IntentRun, Value: "box exec review --space dev -- date", Extra: markdownview.ConfirmExtra("dev/review", testDisk, testBoxID, "privileged")}
		// The view claims both on its updates, in order; Bubble Tea may run
		// their writes in either order.
		click := r.claim(a)
		withdrawal := r.claimWithdraw(1)
		activate := func() {
			if err := click(); err != nil {
				t.Fatal(err)
			}
		}
		withdraw := func() {
			if err := withdrawal(); err != nil {
				t.Fatal(err)
			}
		}
		if reverse {
			withdraw()
			activate()
		} else {
			activate()
			withdraw()
		}
		var active uint64
		err := termio.ReadTabRequests(bytes.NewReader(buf.Bytes()), func(frame termio.TabRequest) {
			switch frame.Op {
			case "present":
				active = frame.PresentGesture
			case "present-withdraw":
				if frame.PresentGesture == active {
					active = 0
				}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if active != 0 {
			t.Errorf("withdraw ran before activation writer: obsolete popup request remains active; frames %s", buf.Bytes())
		}
	}
}
