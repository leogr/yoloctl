// Package testhome isolates yoloctl config and cache lookups in test binaries.
package testhome

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const ownerEnv = "YOLOCTL_TEST_CONFIG_CACHE_OWNER"

// Run is used by TestMain. A child re-executing this test binary inherits
// the parent's paths, including overrides set by the individual test. A
// different binary always makes and cleans up its own directory.
func Run(m *testing.M) {
	binary, err := os.Executable()
	if err != nil {
		panic(fmt.Errorf("find test binary: %w", err))
	}
	if os.Getenv(ownerEnv) == binary {
		m.Run()
		return
	}

	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		panic(fmt.Errorf("resolve test temp directory: %w", err))
	}
	root, err := os.MkdirTemp(tmp, "yoloctl-test-home-")
	if err != nil {
		panic(fmt.Errorf("create private test home: %w", err))
	}
	defer func() {
		if err := os.RemoveAll(root); err != nil {
			panic(fmt.Errorf("remove private test home: %w", err))
		}
	}()

	for key, value := range map[string]string{
		ownerEnv:          binary,
		"XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_CACHE_HOME":  filepath.Join(root, "cache"),
	} {
		if err := os.Setenv(key, value); err != nil {
			panic(fmt.Errorf("set %s for test binary: %w", key, err))
		}
	}
	// Return to the generated test main, which exits with m.Run's status.
	m.Run()
}
