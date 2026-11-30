package testhome

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMain(m *testing.M) {
	Run(m)
}

type testPaths struct {
	Config string
	Cache  string
}

func TestPrivateConfigCache(t *testing.T) {
	const proofEnv = "YOLOCTL_TEST_HOME_PROOF"
	if proof := os.Getenv(proofEnv); proof != "" {
		paths := testPaths{os.Getenv("XDG_CONFIG_HOME"), os.Getenv("XDG_CACHE_HOME")}
		raw, err := json.Marshal(paths)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(proof, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}

	config, cache := os.Getenv("XDG_CONFIG_HOME"), os.Getenv("XDG_CACHE_HOME")
	root := filepath.Dir(config)
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 ||
		config == cache || filepath.Dir(cache) != root || !filepath.IsAbs(root) {
		t.Fatalf("invalid private roots %q %q: %v", config, cache, err)
	}

	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, owner string
	}{
		{"same-test-binary", binary},
		{"different-test-binary", filepath.Join(t.TempDir(), "other.test")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inherited := t.TempDir()
			paths := testPaths{filepath.Join(inherited, "config"), filepath.Join(inherited, "cache")}
			proof := filepath.Join(inherited, "paths.json")
			cmd := exec.CommandContext(t.Context(), binary, "-test.run=^TestPrivateConfigCache$")
			cmd.Env = append(os.Environ(),
				proofEnv+"="+proof,
				ownerEnv+"="+tc.owner,
				"XDG_CONFIG_HOME="+paths.Config,
				"XDG_CACHE_HOME="+paths.Cache,
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("re-exec: %v\n%s", err, out)
			}
			raw, err := os.ReadFile(proof)
			if err != nil {
				t.Fatal(err)
			}
			var got testPaths
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if tc.owner == binary {
				if got != paths {
					t.Fatalf("re-exec lost the fixture's explicit overrides: got %+v, want %+v", got, paths)
				}
				return
			}
			if got.Config == paths.Config || got.Cache == paths.Cache || got.Config == config || got.Cache == cache ||
				got.Config == got.Cache || filepath.Dir(got.Config) != filepath.Dir(got.Cache) || !filepath.IsAbs(got.Config) {
				t.Fatalf("new test binary did not get separate private roots: %+v", got)
			}
			if _, err := os.Stat(filepath.Dir(got.Config)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("test home was not cleaned up: %v", err)
			}
		})
	}
}
