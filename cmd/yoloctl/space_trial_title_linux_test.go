//go:build libkrun && (amd64 || arm64)

package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

func TestTrialCreateStepTitle(t *testing.T) {
	for _, backend := range []string{"libkrun", "lima", "firecracker"} {
		t.Run(backend, func(t *testing.T) {
			stubOperatorClient(t, nil)
			shortYoloctlHome(t)
			old := hostUID
			t.Cleanup(func() { hostUID = old })
			hostUID = func() int { return 1000 }
			_, view, screen := restartPresentationFixture(t, true, prettylog.Normal)
			// A blank workdir stops before provisioning. The same root title
			// is used for the operation and its terminal summary.
			err := resourceCommand(t, "space", "create", "lab", "--account", "tester", "--workdir", " ", "--backend", backend)
			view.Close()
			out := ansi.Strip(screen.String())
			trial := strings.Contains(out, "Creating space lab (libkrun trial)")
			if err == nil || !strings.Contains(out, "Creating space lab") || trial != (backend == "libkrun") || strings.Contains(out, "Created space lab") {
				t.Fatalf("create title: %v, %q", err, out)
			}
		})
	}
}
