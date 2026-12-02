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
		launcher := `"exec $python -I -S ` + openCodeObserveProgram + `" > ` + openCodeObserveWriter
		for _, required := range []string{line, launcher, aircBase64Lines(openCodeObserveScript)} {
			if strings.Contains(recipe, required) != enabled {
				t.Fatalf("reporter config or writer presence differs from feature selection %t", enabled)
			}
		}
	}
}
