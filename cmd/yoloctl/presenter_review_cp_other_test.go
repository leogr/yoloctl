// opus4's pre-review fixture for B2b-2b 78f97b04, kept as a regression test.

package main

import (
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
)

// Pre-review (opus4): box cp of a box in another space of the window. The
// host classes it Confirm with host-stdout (or host-file) plus other-space;
// the worker's admission must accept that pair as it accepts the one-token
// case.
func TestPresenterReviewOtherSpaceCPIsAdmitted(t *testing.T) {
	line := "box cp review:/tmp/report.txt - --space prod"
	if _, err := presentRunForTUI(line, "dev", testDisk, testBoxID, controller.PresentConfirm, []string{warnHostStdout, warnOtherSpace}); err != nil {
		t.Fatalf("host refused the cross-space copy chip: %v", err)
	}
	previous := presented
	t.Cleanup(func() { presented = previous })
	presented = &presentClaim{Class: controller.PresentConfirm, Space: "prod", Source: "dev", DiskID: testDisk, BoxID: testBoxID, Warning: []string{warnHostStdout, warnOtherSpace}}
	req := controller.Request{Method: "box.files.export", Space: "prod"}
	if err := presentRequest(&req, controllerTarget{Space: "prod", DiskID: testDisk}); err != nil {
		t.Fatalf("presentRequest: %v", err)
	}
	if err := admitPresentedRequest(req, testDisk); err != nil {
		t.Fatalf("worker admission refused the confirmed cross-space copy: %v", err)
	}
}
