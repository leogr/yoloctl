package features

import (
	"os/exec"
	"strings"
	"testing"
)

func TestOpenCodeReporterInstallsItsWriterAndTUIConfig(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		var selected []Feature
		if enabled {
			selected = []Feature{registry[OpenCodeObserveFeature]}
		}
		recipe, _, err := renderDockerfile("test", selected, nil)
		if err != nil {
			t.Fatal(err)
		}
		line := `'{"plugin":["file:///usr/local/share/yoloctl/opencode/resume-tui.mjs"]}' > ` + OpenCodeTUIConfig
		link := "ln -sfn " + AgentObserveProgram + " " + openCodeObserveWriter + "\n"
		for _, required := range []string{line, link, openCodeSupportDir + "/resume-runtime.mjs"} {
			if strings.Contains(recipe, required) != enabled {
				t.Fatalf("reporter config or writer presence differs from feature selection %t", enabled)
			}
		}
	}
}

func TestOpenCodeRuntimeAdapter(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for the OpenCode runtime adapter fixture")
	}
	cmd := exec.CommandContext(t.Context(), node, "testdata/opencode-runtime.mjs")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("OpenCode runtime adapter: %v\n%s", err, output)
	}
}
