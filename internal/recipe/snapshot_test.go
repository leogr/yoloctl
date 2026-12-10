package recipe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNamedSnapshotKeepsScreensAndRejectsLinks(t *testing.T) {
	dir := t.TempDir()
	screenDir := filepath.Join(dir, "screens")
	if err := os.Mkdir(screenDir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("fixture.yaml", "version: 1\nscreens: {claude: sample}\nsteps: [{stop: {outcome: ok}}]\n")
	const baseline = "version: 1\nscreens: {ready: {line: 'first', kind: free}}\n"
	write("screens/sample.yaml", baseline)
	// A custom file with a built-in name never shadows the binary's catalog.
	write("workdir-changes.yaml", "invalid custom shadow")
	builtIn, err := NamedSnapshot(dir, "workdir-changes", 64<<10)
	if err != nil || builtIn.Recipe.Source != SourceBuiltin {
		t.Fatalf("built-in precedence: %v, %v", builtIn, err)
	}

	current, err := NamedSnapshot(dir, "fixture", 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	write("screens/sample.yaml", strings.Replace(baseline, "first", "second", 1))
	later, err := NamedSnapshot(dir, "fixture", 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		snap    Snapshot
		pattern string
	}{{current, "first"}, {later, "second"}} {
		r, err := tc.snap.Parse()
		if err != nil {
			t.Fatal(err)
		}
		if _, ok, err := r.ScreensFor("claude"); !ok || err != nil {
			t.Fatalf("snapshot screen resolution: %v, %v", ok, err)
		}
		if !strings.Contains(string(tc.snap.Screens["screens/sample"].Raw), tc.pattern) {
			t.Fatalf("missing %s snapshot", tc.pattern)
		}
	}
	if _, err := NamedSnapshot(dir, "../fixture", 64<<10); err == nil {
		t.Fatal("accepted traversal")
	}
	if err := os.Rename(screenDir, filepath.Join(dir, "saved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("saved", screenDir); err != nil {
		t.Fatal(err)
	}
	if _, err := NamedSnapshot(dir, "fixture", 64<<10); err == nil {
		t.Fatal("followed screen directory symlink")
	}
}

func TestNamedSnapshotRechecksChangedFiles(t *testing.T) {
	const base = "version: 1\nscreens: {claude: sample}\nsteps: [{stop: {outcome: ok}}]\n"
	count := 0
	s, err := snapshot("fixture", func(name string) (string, []byte, error) {
		if name == "fixture" {
			return name, []byte(base), nil
		}
		count++
		value := "second"
		if count == 1 {
			value = "first"
		}
		return name, []byte("version: 1\nscreens: {ready: {line: " + value + "}}\n"), nil
	})
	if err != nil || count != 4 || !strings.Contains(string(s.Screens["screens/sample"].Raw), "second") {
		t.Fatalf("snapshot did not retry changing screen: reads=%d result=%v err=%v", count, s, err)
	}
}
