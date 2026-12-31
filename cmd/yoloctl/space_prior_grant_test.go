package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func TestPriorGrantWithSeparateCache(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root, err := layout.VMImageBuildDir("libkrun")
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	project, err = filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}

	// The same saved grant can start before installing the trial binary.
	for _, backend := range []string{"lima", "firecracker"} {
		boot := &spaceconfig.Bootstrap{
			Name: "dev", DiskID: controllerPathTestDiskID,
			VM:     spaceconfig.VMSettings{Backend: backend},
			Mounts: []spaceconfig.Mount{{Source: project, Writable: true}},
		}
		identity := &spaceconfig.Config{AccountDiskID: boot.DiskID}
		if err := rejectSpaceHostPath(project, identity); err != nil {
			t.Errorf("%s add: %v", backend, err)
		}
		if err := rejectExistingSpaceHostPath(project, identity); err != nil {
			t.Errorf("%s remove: %v", backend, err)
		}
		if _, err := shareMounts(boot); err != nil {
			t.Errorf("%s lost a previously usable project: %v", backend, err)
		}
	}
}
