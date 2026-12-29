package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func TestLimactlVersionParse(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("YOLOCTL_HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	script := "#!/bin/sh\n[ \"$#\" = 1 ] && [ \"$1\" = --version ] || exit 1\nprintf '%s' \"$PROBE_VERSION\"\n"
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		out, want string
		ok        bool
	}{
		{"limactl version 1.0.4\n", "1.0.4", true},
		{"limactl version 218b564\n", "218b564", true},
		{"limactl version 1.2.3+build.42\n", "1.2.3+build.42", true},
		{"limactl\n", "", false},
	}
	for _, c := range cases {
		t.Setenv("PROBE_VERSION", c.out)
		got := vmhost.InspectHostTools(t.Context()).Limactl
		ok := got != ""
		if got != c.want || ok != c.ok {
			t.Errorf("input %q: got (%q,%v) want (%q,%v)", c.out, got, ok, c.want, c.ok)
		}
	}
}

func TestVersionJSONTeamMarker(t *testing.T) {
	var buf strings.Builder
	if err := writeVersionJSON(&buf, collectVersions(t.Context())); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"yolo_team": true`) {
		t.Fatalf("missing team marker: %s", buf.String())
	}
}
