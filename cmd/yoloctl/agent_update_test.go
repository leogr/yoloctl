package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/layout"
)

type agentUpdateFixtureBox struct {
	name, agent, status string
}

func runAgentUpdateFixture(t *testing.T, boxes []agentUpdateFixtureBox, flags ...string) (messages, actions []string, err error) {
	t.Helper()
	var inventory bytes.Buffer
	encoder := json.NewEncoder(&inventory)
	names := make(map[string]string)
	var inspect []map[string]string
	for i, box := range boxes {
		id := fmt.Sprintf("%064x", i+1)
		names[id] = box.name
		inspect = append(inspect, map[string]string{"Id": id, "Name": box.name})
		if err := encoder.Encode(container.Container{
			ID: id, Name: box.name, Status: box.status, Labels: "yoloctl.agent=" + box.agent,
		}); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(inspect)
	if err != nil {
		t.Fatal(err)
	}
	_, calls := maintenanceTargetFixture(t, string(raw))
	t.Setenv("YOLOCTL_TEST_MAINTENANCE_LIST", inventory.String())
	wire, _ := captureCLIRecords(t)
	cmd := newAgentUpdateCmd()
	cmd.SetArgs(append([]string{"codex", "--space", "fixture"}, flags...))
	cmd.SetIn(strings.NewReader(""))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	err = cmd.ExecuteContext(t.Context())

	for _, line := range readCLIRecords(t, wire) {
		messages = append(messages, line.Message)
	}
	for _, call := range calls() {
		switch call[2] {
		case "ps":
			actions = append(actions, "list")
		case "inspect":
			actions = append(actions, "inspect "+call[5])
		case "exec":
			if call[4] == "yoloctl-maint" && slices.Contains(call[14:], "npm") {
				actions = append(actions, "install "+names[call[13]])
			} else if call[8] == "env" {
				actions = append(actions, "pgrep "+names[call[7]])
			} else {
				actions = append(actions, call[8]+" "+names[call[7]])
			}
		default:
			t.Fatalf("unexpected engine call %v", call)
		}
	}
	return messages, actions, err
}

func TestAgentUpdateBulkSkipsOnlyConfirmedStopped(t *testing.T) {
	boxes := []agentUpdateFixtureBox{
		{"zz-live", "codex", "Up (healthy)"},
		{"bb-exited", "codex", "Exited (0) 2 hours ago"},
		{"dd-created", "codex", "Created"},
		{"cc-stopped", "codex", "Stopped"},
		{"aa-unknown", "codex", "Unknown"},
		{"qq-empty", "codex", ""},
		{"rr-transition", "codex", "Restarting (1) 3 seconds ago"},
		{"ss-malformed", "codex", "Exited (invalid)"},
		{"pp-other", "opencode", "Exited (0) 2 hours ago"},
	}
	updated := []string{"aa-unknown", "qq-empty", "rr-transition", "ss-malformed", "zz-live"}
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("force=%t", force), func(t *testing.T) {
			messages, actions, err := runAgentUpdateFixture(t, boxes, fmt.Sprintf("--force=%t", force))
			if err != nil {
				t.Fatal(err)
			}
			wantActions := []string{"list"}
			for _, name := range updated {
				wantActions = append(wantActions, "inspect "+name)
				if !force {
					wantActions = append(wantActions, "pgrep "+name)
				}
				wantActions = append(wantActions, "install "+name)
			}
			if !slices.Equal(actions, wantActions) {
				t.Fatalf("engine actions = %q, want %q", actions, wantActions)
			}
			want := []string{
				"skipping bb-exited (not running, Exited (0) 2 hours ago)",
				"skipping cc-stopped (not running, Stopped)",
				"skipping dd-created (not running, Created)",
				"updating @openai/codex in 5 box(es) (latest release)",
			}
			for i, name := range updated {
				want = append(want, fmt.Sprintf("[%d/5] %s", i+1, name), "  updating @openai/codex...")
			}
			if !slices.Equal(messages, want) {
				t.Fatalf("messages = %q, want %q", messages, want)
			}
		})
	}
}

func TestAgentUpdateBulkAllStoppedAndNoMatch(t *testing.T) {
	for _, tc := range []struct {
		name, agent, wantError string
		wantMessages           []string
	}{
		{"all stopped", "codex", "", []string{
			"skipping aa-old (not running, Created)",
			"skipping zz-old (not running, Exited (1) 2 hours ago)",
			"no running boxes with yoloctl.agent=codex in space fixture",
		}},
		{"no match", "opencode", "no boxes with yoloctl.agent=codex in space fixture", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			messages, actions, err := runAgentUpdateFixture(t, []agentUpdateFixtureBox{
				{"zz-old", tc.agent, "Exited (1) 2 hours ago"}, {"aa-old", tc.agent, "Created"},
			})
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
			if !slices.Equal(actions, []string{"list"}) || !slices.Equal(messages, tc.wantMessages) {
				t.Fatalf("actions = %q, messages = %q, want only list and %q", actions, messages, tc.wantMessages)
			}
		})
	}
}

func TestAgentUpdatePreservesErrorsAndExplicitSelection(t *testing.T) {
	boxes := []agentUpdateFixtureBox{
		{"cc-live", "codex", "Up"},
		{"bb-old", "codex", "Exited (0) 2 hours ago"},
		{"aa-unknown", "codex", "Unknown"},
		{"peer", "opencode", "Stopped"},
		{"ancient", "", "Up"},
	}
	for _, tc := range []struct {
		name, listExit, execExit, wantError string
		flags, actions                      []string
	}{
		{"list failure", "17", "", "list boxes:", nil, []string{"list"}},
		{"explicit label mismatch", "", "", "has yoloctl.agent=opencode, not codex", []string{"--agentbox", "peer"}, []string{"list"}},
		{"explicit without an agent label", "", "", `box "ancient" was created before yoloctl noted a box's agent. Recreate it, then repeat this command: yoloctl box recreate ancient --space fixture. Files stored only in its container are lost.`, []string{"--agentbox", "ancient"}, []string{"list"}},
		{"explicit stopped", "", "7", `box "bb-old" is stopped in space "fixture"; start it with: yoloctl box start bb-old --space fixture`, []string{"--agentbox", "bb-old", "--force"},
			[]string{"list"}},
		{"unknown install failure", "", "7", "update @openai/codex in aa-unknown", []string{"--force"},
			[]string{"list", "inspect aa-unknown", "install aa-unknown", "test aa-unknown"}},
		{"preflight rejects missing process", "", "1", "no \"codex\" process running in box \"aa-unknown\"", nil,
			[]string{"list", "inspect aa-unknown", "pgrep aa-unknown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.listExit != "" {
				t.Setenv("YOLOCTL_TEST_MAINTENANCE_LIST_EXIT", tc.listExit)
			}
			if tc.execExit != "" {
				t.Setenv("YOLOCTL_TEST_MAINTENANCE_EXEC_EXIT", tc.execExit)
			}
			_, actions, err := runAgentUpdateFixture(t, boxes, tc.flags...)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
			if !slices.Equal(actions, tc.actions) {
				t.Fatalf("engine actions = %q, want %q", actions, tc.actions)
			}
		})
	}
}

// Recreate needs the saved settings, so a very old box that lost them gets the
// sentence that starts with destroy.
func TestAgentUpdateOfAnUnlabeledBoxNamesAStepThatWorks(t *testing.T) {
	c, _ := maintenanceTargetFixture(t, "[]")
	raw, err := json.Marshal(container.Container{ID: strings.Repeat("a", 64), Name: "ancient", Status: "Up", Labels: agentbox.LabelAgentbox + "=ancient"})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOLOCTL_TEST_MAINTENANCE_LIST", string(raw)+"\n")
	saveCompletionBox(t, "fixture", "ancient")
	path, err := layout.BoxPath("fixture", "ancient")
	if err != nil {
		t.Fatal(err)
	}
	refusal := func() string {
		_, _, err := selectAgentUpdateTargets(t.Context(), c, "codex", "ancient", "fixture")
		if !IsUserError(err) {
			t.Fatalf("got %v", err)
		}
		return err.Error()
	}
	const recreate = "yoloctl box recreate ancient --space fixture"
	if got := refusal(); !strings.Contains(got, recreate) {
		t.Errorf("with settings: %q", got)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := refusal(); !strings.Contains(got, recreate) {
		t.Errorf("with unreadable settings: %q", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got, want := refusal(), orphanedBox("fixture", "ancient").Error(); got != want {
		t.Errorf("without settings: got %q, want %q", got, want)
	}
}

func TestMorningExplicitStoppedAgentUpdateNamesStart(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("force=%t", force), func(t *testing.T) {
			t.Setenv("YOLOCTL_TEST_MAINTENANCE_EXEC_EXIT", "1")
			_, actions, err := runAgentUpdateFixture(t, []agentUpdateFixtureBox{{"coder", "codex", "Exited (0) 2 hours ago"}}, "--agentbox", "coder", fmt.Sprintf("--force=%t", force))
			const want = `box "coder" is stopped in space "fixture"; start it with: yoloctl box start coder --space fixture`
			if err == nil || err.Error() != want || !slices.Equal(actions, []string{"list"}) {
				t.Fatalf("error %v; engine actions %q; want %q and list only", err, actions, want)
			}
		})
	}
}
