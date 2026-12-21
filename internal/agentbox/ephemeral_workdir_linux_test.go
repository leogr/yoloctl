//go:build linux

package agentbox

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/sandbox"
)

func TestNativePlanUsesOnlyTheEphemeralBoxFolder(t *testing.T) {
	c, current, release := nativeContainerPlanFixture(t)
	c.Workdir = Workdir{Mode: WorkdirModeEphemeral, Source: "/srv/elsewhere", Canonical: "/srv/canonical"}
	policy, err := ComposePolicy(c)
	if err != nil {
		t.Fatal(err)
	}
	options, _, err := planNativeContainer(c, c.Image, current, release, strings.Repeat("d", 32), policy)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range options.Mounts {
		if strings.HasPrefix(m.Source, "/srv/") {
			t.Fatalf("a declared path is bound: %+v", m)
		}
		found = found || m.Source == sandbox.AgentboxDirHost(c.Name) && m.Destination == "/workdir"
	}
	if !found {
		t.Fatalf("own folder is not bound: %+v", options.Mounts)
	}
}
