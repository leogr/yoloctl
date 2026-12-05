package features

import (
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
		for _, required := range []string{line, link} {
			if strings.Contains(recipe, required) != enabled {
				t.Fatalf("reporter config or writer presence differs from feature selection %t", enabled)
			}
		}
	}
}
