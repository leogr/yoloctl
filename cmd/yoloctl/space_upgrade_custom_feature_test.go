package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/spf13/cobra"
)

// The upgrade reads every custom feature before it looks at the space. Until
// then nothing is replaced or selected, whether or not a box uses the file.
func TestSpaceUpgradeRefusesUnusableCustomFeaturesFirst(t *testing.T) {
	const install = "install:\n  kind: dockerfile\n  dockerfile: RUN true\n"
	for _, tc := range []struct{ name, yaml, want string }{
		// Valid in v0.5.0. The built-in rust feature came later.
		{"rust", "name: rust\n" + install, "FILE conflicts with the built-in rust. Copy the custom feature under a free name, update its name field and all its references with the matching builds, then move FILE out of the catalog and run yoloctl space upgrade work again."},
		{"yolo.team", "name: yolo.team\n" + install, "FILE conflicts with the built-in yolo.team. Copy the custom feature under a free name, update its name field and all its references with the matching builds, then move FILE out of the catalog and run yoloctl space upgrade work again."},
		// v0.5.0 ignored an unknown field.
		{"tools", "name: tools\nversion: 2\n" + install, "Could not read the custom feature file FILE (yaml: unmarshal errors: line 2: field version not found in type features.Feature). Correct it, then run yoloctl space upgrade work again."},
		{"other", "name: tools\n" + install, `Could not read the custom feature file FILE (feature name "tools" must equal filename "other" (rename the file or update the YAML)). Correct it, then run yoloctl space upgrade work again.`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			dir, err := layout.FeaturesDir()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, tc.name+".yaml")
			if err := os.WriteFile(file, []byte(tc.yaml), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := &cobra.Command{Use: "upgrade"}
			cmd.SetContext(t.Context())
			err = hostControllerLifecycle("upgrade")(cmd, []string{"work"})
			if want := strings.ReplaceAll(tc.want, "FILE", file); err == nil || err.Error() != want {
				t.Fatalf("got  %v\nwant %s", err, want)
			}
		})
	}
}
