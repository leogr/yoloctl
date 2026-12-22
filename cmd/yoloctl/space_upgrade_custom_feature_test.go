package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/spf13/cobra"
)

// The upgrade reads every custom feature, capability and agent before it looks
// at the space. Until then nothing is replaced or selected, whether or not a
// box uses the file.
func TestSpaceUpgradeRefusesUnusableCustomFilesFirst(t *testing.T) {
	const install = "install:\n  kind: dockerfile\n  dockerfile: RUN true\n"
	const grants = "grants:\n  network:\n    egress:\n      - hosts: [crates.io]\n        ports: [443]\n"
	for _, tc := range []struct{ name, yaml, want string }{
		// Valid in v0.5.0. The built-in rust feature came later.
		{"features/rust", "name: rust\n" + install, "FILE conflicts with the built-in rust. Copy the custom feature under a free name, update its name field and all its references with the matching builds, then move FILE out of the catalog and run yoloctl space upgrade work again."},
		{"features/yolo.team", "name: yolo.team\n" + install, "FILE conflicts with the built-in yolo.team. Copy the custom feature under a free name, update its name field and all its references with the matching builds, then move FILE out of the catalog and run yoloctl space upgrade work again."},
		// v0.5.0 ignored an unknown field.
		{"features/tools", "name: tools\nversion: 2\n" + install, "Could not read the custom feature file FILE (yaml: unmarshal errors: line 2: field version not found in type features.Feature). Correct it, then run yoloctl space upgrade work again."},
		{"features/other", "name: tools\n" + install, `Could not read the custom feature file FILE (feature name "tools" must equal filename "other" (rename the file or update the YAML)). Correct it, then run yoloctl space upgrade work again.`},
		// The built-in network.rust capability came after v0.5.0 too.
		{"capabilities/network.rust", "name: network.rust\n" + grants, "FILE conflicts with the built-in network.rust. Copy the custom capability under a free name, set its name field and update all its references with the matching builds, then move FILE out of the catalog and run yoloctl space upgrade work again."},
		{"capabilities/crates", "name: network.crates\n" + grants, `Could not read the custom capability file FILE (capability name "network.crates" must equal filename "crates"). Correct it, then run yoloctl space upgrade work again.`},
		// v0.5.0 wrote launch_env itself when it copied one of its agents.
		{"agents/my-pi", v050AgentCopy, "Could not read the custom agent file FILE (rename launch_env to required_env in the host agent catalog file). Correct it, then run yoloctl space upgrade work again."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			file := writeCatalogFile(t, tc.name, tc.yaml)
			cmd := &cobra.Command{Use: "upgrade"}
			cmd.SetContext(t.Context())
			err := hostControllerLifecycle("upgrade")(cmd, []string{"work"})
			if want := strings.ReplaceAll(tc.want, "FILE", file); err == nil || err.Error() != want {
				t.Fatalf("got  %v\nwant %s", err, want)
			}
		})
	}
}

// What agent copy of v0.5.0 wrote for Pi, without its comments and secrets.
const v050AgentCopy = "name: my-pi\nimage: yoloctl/agentbox:ubuntu-24.04\ncommand: pi\nstate_container_path: /home/sandbox/.pi\nlaunch_env:\n  PI_CODING_AGENT_DIR: '{{state_dir}}/agent'\n"

func writeCatalogFile(t *testing.T, name, yaml string) string {
	t.Helper()
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, filepath.FromSlash(name)+".yaml")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

// An agent that is corrected for this build can't be read by the build that the
// space still runs. That one can be needed to change the references of a feature
// or a capability, so the agent is named last.
func TestSpaceUpgradeNamesCustomAgentsLast(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	agent := writeCatalogFile(t, "agents/my-pi", v050AgentCopy)
	capability := writeCatalogFile(t, "capabilities/network.rust", "name: network.rust\n")
	feature := writeCatalogFile(t, "features/rust", "name: rust\n")
	// Nothing reads a copy with the name of a built-in agent.
	writeCatalogFile(t, "agents/pi", "no agent\n")
	for _, file := range []string{feature, capability, agent} {
		if err := checkUpgradeCatalogs("work"); err == nil || !strings.Contains(err.Error(), file) {
			t.Fatalf("got %v, want %s", err, file)
		}
		if file != agent {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeCatalogFile(t, "agents/my-pi", strings.Replace(v050AgentCopy, "launch_env", "required_env", 1))
	if err := checkUpgradeCatalogs("work"); err != nil {
		t.Fatalf("after the corrections: %v", err)
	}
}
