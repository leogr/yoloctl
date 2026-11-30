package main

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/spf13/cobra"
)

// The host half of
// the chain through the real command tree. A chip-started process runs the
// real `box exec` and `box list` commands; the request they send must carry
// the chip's claim and pass the controller's two admission checks. Without
// the presentRequest call in routeControllerCommands this fails.
func TestChipHostRequestCarriesTheChip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	oldTarget := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = oldTarget; presented = nil })
	for _, tc := range []struct {
		line, method, box string
	}{
		{"box exec review --space dev -- git status --short", "box.exec", testBoxID},
		{"box list --space dev --json", "box.list", ""},
	} {
		var sent []controller.Request
		controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
			return controllerTarget{Space: "dev", DiskID: testDisk, Call: func(_ context.Context, req controller.Request, _ controller.ClientIO) error {
				sent = append(sent, req)
				return nil
			}}, nil
		}
		presented = &presentClaim{Class: controller.PresentRun, Space: "dev", DiskID: testDisk, BoxID: tc.box}
		root := newClientRootCmd()
		root.SetArgs(strings.Fields(tc.line))
		root.SetIn(strings.NewReader(""))
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SilenceErrors = true
		if err := root.ExecuteContext(t.Context()); err != nil {
			t.Fatalf("%s: %v", tc.line, err)
		}
		found := false
		for _, req := range sent {
			if req.Method != tc.method {
				continue
			}
			found = true
			if req.Present == nil || !reflect.DeepEqual(*req.Present, controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: tc.box}) {
				t.Fatalf("%s: the request left the host without the chip's claim: %+v", tc.line, req.Present)
			}
			if err := controller.Authorize(controller.Principal{}, req, "dev", controllerOperations); err != nil {
				t.Fatalf("%s: Authorize refused the host's own request: %v", tc.line, err)
			}
			if err := admitPresentedRequest(req, testDisk); err != nil {
				t.Fatalf("%s: the worker's admission refused the host's own request: %v", tc.line, err)
			}
		}
		if !found {
			t.Fatalf("%s: no %s request was sent (%d requests)", tc.line, tc.method, len(sent))
		}
	}
}
