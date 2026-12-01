// archyAstra's and archyAstra2's review fixtures for B2b-2b 1dcbaab9, kept as
// regression tests.

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/termio"
)

func TestPresenterReviewR3NamedReadsBeforeFirstChatEnrollment(t *testing.T) {
	for _, line := range []string{"box logs review", "box show review", "box inspect review", "box session review", "box diff review"} {
		t.Run(line, func(t *testing.T) {
			for _, target := range []runTarget{
				{Name: "review", ID: testBoxID, Running: true},
				{Name: "review", Reason: runNoID},
			} {
				r := answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{target}}, nil)
				card := runCard(t, r, line, testDisk)
				if !strings.HasPrefix(card.Label, "▶ Run") {
					t.Fatalf("read %q on declared box (id %q): label=%q note=%q", line, target.ID, card.Label, card.Note)
				}
			}
		})
	}
}

func TestPresenterReviewR3CrossSpaceConfirmWireCarriesBothDisks(t *testing.T) {
	r := withOther(t, runTargetReply{DiskID: prodDisk, Boxes: []runTarget{}}, false, false)
	card := runCard(t, r, "box list --space prod", testDisk)
	if !strings.HasPrefix(card.Label, "⚠ Confirm") {
		t.Fatalf("card: %+v", card)
	}
	var frame bytes.Buffer
	r.requests = &frame
	if err := r.activate(card.Chip); err != nil {
		t.Fatal(err)
	}
	var received []termio.TabRequest
	if err := termio.ReadTabRequests(&frame, func(req termio.TabRequest) { received = append(received, req) }); err != nil {
		t.Fatal(err)
	}
	if len(received) != 1 {
		t.Fatalf("%d frames", len(received))
	}
	req := received[0]
	if req.ValidatePresent() != nil || req.PresentSourceDisk != testDisk || req.PresentDisk != prodDisk || req.PresentClass != termio.PresentConfirm {
		t.Fatalf("unexpected request: %+v", req)
	}
}
