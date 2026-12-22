package observe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The listener report has one form in a tracked generation and in the private
// folder of an unmanaged launch. Neither reader accepts the other's folder.
func TestOpenCodeAIRCInGenerationAndLaunch(t *testing.T) {
	f := mountedRoot(t)
	uid, gid := os.Getuid(), os.Getgid()
	selector := LaunchSelector(strings.Repeat("a", 32))
	if err := PrepareLaunch(f.dir, selector, "", uid, gid); err != nil {
		t.Fatal(err)
	}
	generation := filepath.Join(f.dir, genName(7))
	if err := os.Mkdir(generation, 0o700); err != nil {
		t.Fatal(err)
	}
	const root = "ses_0123456789abCdEf0123456789"
	for _, tc := range []struct {
		name, folder string
		read         func() (OpenCodeAIRC, error)
	}{
		{"generation", generation, func() (OpenCodeAIRC, error) { return ReadOpenCodeAIRC(f.dir, 7, uid) }},
		{"launch", filepath.Join(f.dir, launchName(selector)), func() (OpenCodeAIRC, error) { return ReadLaunchOpenCodeAIRC(f.dir, selector, uid) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(tc.folder, openCodeAIRCFile)
			if got, err := tc.read(); err == nil {
				t.Fatalf("no report gave %+v", got)
			}
			write := func(text string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(file, mode); err != nil {
					t.Fatal(err)
				}
			}
			armed := `{"root":"` + root + `","directory":"/workdir","pid":29,"since":"2026-12-22T00:00:00Z","state":"armed"}`
			write(`{"state":"ready"}`, 0o600)
			if got, err := tc.read(); err != nil || got.State != "ready" || got.Root != "" {
				t.Fatalf("ready report: %+v, %v", got, err)
			}
			write(armed, 0o600)
			if got, err := tc.read(); err != nil || got.State != "armed" || got.Root != root || got.Directory != "/workdir" || got.PID != 29 {
				t.Fatalf("armed report: %+v, %v", got, err)
			}
			write(armed, 0o644)
			if got, err := tc.read(); err == nil {
				t.Fatalf("a public report gave %+v", got)
			}
			write(strings.Replace(armed, root, "ses_other", 1), 0o600)
			if got, err := tc.read(); err == nil {
				t.Fatalf("an invalid root gave %+v", got)
			}
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		})
	}
	if _, err := ReadLaunchOpenCodeAIRC(f.dir, "gen-7", uid); err == nil {
		t.Fatal("an invalid selector was accepted")
	}
}
