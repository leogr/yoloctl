// archyAstra's and archyAstra2's review fixtures for B2b-2b 1dcbaab9, kept as
// regression tests.

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/leogr/yoloctl/internal/termio"
)

func TestPresenterReviewR3Round2DiskFieldsOnWire(t *testing.T) {
	for _, c := range []struct {
		line  string
		other bool
	}{
		{"space list", false}, {"box list --all-spaces", false}, {"box list --space prod", true}, {"box show review --space prod", true},
	} {
		t.Run(c.line, func(t *testing.T) {
			r := stoppedRun()
			if c.other {
				r = withOther(t, runTargetReply{DiskID: prodDisk, Boxes: []runTarget{{Name: "review", ID: testBoxID}}}, false, false)
			}
			var wire bytes.Buffer
			r.requests = &wire
			card := runCard(t, r, c.line, testDisk)
			if card.Chip.Kind != markdownview.IntentRun {
				t.Fatalf("missing chip, %q", card.Note)
			}
			if err := r.activate(card.Chip); err != nil {
				t.Fatal(err)
			}
			count := 0
			err := termio.ReadTabRequests(&wire, func(req termio.TabRequest) {
				count++
				if err := req.ValidatePresent(); err != nil {
					t.Fatal(err)
				}
				if req.PresentClass != termio.PresentConfirm {
					t.Fatalf("class %q", req.PresentClass)
				}
				decision, err := presentRunForTUI(req.PresentLine, "dev", req.PresentDisk, req.PresentBoxID, req.PresentClass, req.Warning())
				if err != nil {
					t.Fatal(err)
				}
				if c.other {
					if req.PresentDisk != prodDisk || req.PresentSourceDisk != testDisk || decision.Space != "prod" {
						t.Fatalf("wrong source or target: %+v", req)
					}
				} else if req.PresentDisk != testDisk || req.PresentSourceDisk != "" || req.PresentWarning != warnHostWideRead || decision.Space != "" {
					t.Fatalf("wrong host-wide request: %+v", req)
				}
				if strings.Contains(c.line, "show") && req.PresentBoxID != testBoxID {
					t.Errorf("missing named target")
				}
			})
			if err != nil || count != 1 {
				t.Fatalf("read count %d, err %v", count, err)
			}
		})
	}
}
