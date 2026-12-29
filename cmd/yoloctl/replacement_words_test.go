package main

import (
	"strings"
	"testing"
)

// A person who reads what a replacement costs also reads what stays: the
// conversations are in the accounts, on the data disk.
func TestHelpSaysWhatAReplacementKeeps(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	root := newClientRootCmd()
	for _, tc := range []struct{ command, want string }{
		{"space recreate", "Accounts, conversations, box settings and host workdirs stay. Running sessions stop. Ephemeral workdirs, container images, each box’s .cache, files in memory (tmpfs) and files stored only in containers are lost. Start boxes explicitly afterward."},
		{"space upgrade", "any box that needs recreation and was not recreated will stop. Its conversations stay. Its running sessions and port forwards stop, and its tmpfs contents are lost."},
		{"space export", "Host projects, VM images, container contents, ephemeral workdirs and running sessions are excluded."},
		{"space start", "tries to start a session using the box’s agent session default. A restarted session_command workload is started again. Box and account commands"},
	} {
		cmd, _, err := root.Find(strings.Fields(tc.command))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(flat(cmd.Long), tc.want) {
			t.Errorf("%s does not say %q:\n%s", tc.command, tc.want, cmd.Long)
		}
	}
	start, _, err := root.Find([]string{"space", "start"})
	if err != nil {
		t.Fatal(err)
	}
	const want = "With --update-controller, restart without asking the boxes whose agent sessions still run the previous build; each restart tries to start a session using the box's agent session default"
	if flag := start.Flags().Lookup("restart-sessions"); flag == nil || flag.Usage != want {
		t.Errorf("--restart-sessions: %+v", flag)
	}
	if want := "At the end of the upgrade, any box that needs recreation and was not recreated will stop. Its conversations stay. Its running sessions and port forwards stop, and its tmpfs contents are lost."; upgradeStopWarning != want {
		t.Errorf("the upgrade's warning: %s", upgradeStopWarning)
	}
}
