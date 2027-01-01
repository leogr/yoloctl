//go:build libkrun

package libkrun

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestLauncherKeepsTheRaisedFileLimit(t *testing.T) {
	const inner = "YOLOCTL_TEST_FILE_LIMIT"
	if os.Getenv(inner) == "" {
		// Go reads the shell's limit at the start, so begin again below a shell with a low one.
		cmd := exec.Command("sh", "-c", `ulimit -Sn 256 && exec "$0" -test.run='^TestLauncherKeepsTheRaisedFileLimit$'`, os.Args[0])
		cmd.Env = append(os.Environ(), inner+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	shell, err := os.Open("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shell.Close() }()
	cmd, err := launcherCommand(shell, "")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Args = []string{"sh", "-c", "ulimit -Sn"}
	out, err := cmd.Output()
	if limit := strings.TrimSpace(string(out)); err != nil || limit == "" || limit == "256" {
		t.Fatalf("limit of the launcher for open files: %q, %v", out, err)
	}
}
