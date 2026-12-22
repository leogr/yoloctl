package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// A box that cannot write its workdir needs only a read-only grant for it.
func TestReadOnlyGrantServesAReadOnlyBox(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	log := fakeVMCommands(t)
	def, dir := canonicalTempDir(t), canonicalTempDir(t)
	grant := func(writable bool) []spaceconfig.Mount {
		return []spaceconfig.Mount{{Source: def, Writable: true}, {Source: dir, Writable: writable}}
	}
	saveSpaceForTest(t, "work", def, grant(false)...)
	workdir, _, err := agentbox.NewHostWorkdir(dir)
	if err != nil {
		t.Fatal(err)
	}
	box := func(change func(*agentbox.Config)) *agentbox.Config {
		cfg := &agentbox.Config{Name: "reader", Space: "work", Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: workdir}
		change(cfg)
		return cfg
	}
	readOnly := box(func(*agentbox.Config) {})
	writable := box(func(c *agentbox.Config) { c.Capabilities = []string{capabilities.WorkdirWriteCapability} })
	for name, tc := range map[string]struct {
		cfg   *agentbox.Config
		probe string // "" when the grant is refused
	}{
		"read-only":           {readOnly, "-r"},
		"writable":            {writable, ""},
		"second writable use": {box(func(c *agentbox.Config) { c.Mounts = []agentbox.Mount{{Source: dir, Target: "/srv/data"}} }), ""},
		"second read-only use": {box(func(c *agentbox.Config) {
			c.Mounts = []agentbox.Mount{{Source: dir, Target: "/srv/data", ReadOnly: true}}
		}), "-r"},
	} {
		_ = os.Remove(log)
		_, err := validateAgentboxRuntime(t.Context(), container.NewWithOutput("work", io.Discard, io.Discard), tc.cfg, false)
		if tc.probe == "" {
			if err == nil || !strings.Contains(err.Error(), "needs write access but its space") {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		asked, _ := os.ReadFile(log)
		if err != nil || !strings.Contains(string(asked), "test "+tc.probe+" "+dir) {
			t.Errorf("%s: %v, asked the VM:\n%s", name, err, asked)
		}
	}
	// A grant may become read-only under the first box, not under the second:
	// the comparison validateControllerGrants makes for every box.
	after := &spaceconfig.Config{Mounts: grant(false)}
	for cfg, want := range map[*agentbox.Config]bindGrantStatus{readOnly: bindGrantOK, writable: bindReadOnlyConflict} {
		for _, bind := range agentboxHostMounts(cfg) {
			if got := classifyBindGrant(after, bind.Path, bind.Writable); got != want {
				t.Errorf("writable %v: %v, want %v", cfg.WorkdirWritable(), got, want)
			}
		}
	}
}
