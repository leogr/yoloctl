package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestFlagHelpDoesNotPromoteExamplesToMetavariables(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		command   func() *cobra.Command
		forbidden string
		want      string
	}{
		{
			name:      "box create features",
			command:   newAgentboxCreateCmd,
			forbidden: "--features yoloctl image build --features FEATURE --tag REF",
			want:      "manual yoloctl image build --features FEATURE --tag REF path",
		},
		{
			name:      "space create no-start",
			command:   newSpaceCreateCmd,
			forbidden: "--no-start yoloctl space start",
			want:      "Initialize the account disk, then leave the VM stopped",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cmd := tc.command()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			if err := cmd.Help(); err != nil {
				t.Fatalf("render help: %v", err)
			}
			help := out.String()
			if strings.Contains(help, tc.forbidden) {
				t.Fatalf("help promoted an example to a flag metavariable:\n%s", help)
			}
			if !strings.Contains(help, tc.want) {
				t.Fatalf("help lost the intended usage guidance %q:\n%s", tc.want, help)
			}
		})
	}
}

func TestBoxHelpSeparatesSavedSettingsFromPersonalArguments(t *testing.T) {
	for _, cmd := range []*cobra.Command{newAgentboxCreateCmd(), newAgentboxCopyCmd(), newAgentboxSetCmd()} {
		t.Run(cmd.Name(), func(t *testing.T) {
			var out bytes.Buffer
			cmd.SetOut(&out)
			if err := cmd.Help(); err != nil {
				t.Fatal(err)
			}
			help := strings.Join(strings.Fields(out.String()), " ")
			want := []string{
				"Save a model name or exact ID for eligible agent launches",
				"For Pi and OpenCode, use provider/model when you specify a model.",
				"Save an effort level for eligible agent launches",
			}
			if cmd.Name() == "set" {
				want = append(want, "yoloctl box set coder --model opus",
					"yoloctl box set demo --agent-session-default=new",
					"Its agent session default applies at launch.",
					"yoloctl passes them unchanged after all managed arguments.")
			} else {
				want = append(want, "With --manifest-only there is no launch, so yoloctl ignores the override.",
					"Save non-secret arguments to pass unchanged after all managed agent arguments.")
			}
			if cmd.Name() != "create" {
				want = append(want, "Use --agent-extra-args= to clear the list. A space is an argument.")
			}
			for _, phrase := range want {
				if !strings.Contains(help, phrase) {
					t.Errorf("missing help: %q", phrase)
				}
			}
			for _, stale := range []string{"--agent-extra-args=--model,opus", "-m/--model can be omitted", "restarts and resumes its conversation"} {
				if strings.Contains(help, stale) {
					t.Errorf("stale help: %q", stale)
				}
			}
		})
	}
}

func TestBoxCreateDoesNotExposeRemovedWorkdirSync(t *testing.T) {
	t.Parallel()

	cmd := newAgentboxCreateCmd()
	if flag := cmd.Flags().Lookup("sync"); flag != nil {
		t.Fatalf("box create still exposes removed --sync flag: %+v", flag)
	}
}

func TestLaunchAndSessionHelp(t *testing.T) {
	const when = "The session override applies only if this command launches the agent."
	for _, tc := range []struct {
		cmd  *cobra.Command
		want []string
	}{
		{newAgentboxStartCmd(), []string{when}},
		{newAgentboxAttachCmd(), []string{when, "It never restarts the box.", "Claude, Codex, agy, OpenCode and Pi support conversation tracking.", "box restart BOX --agent-session=new"}},
		{newAgentboxUseCmd(), []string{when}},
		{newAgentboxRestartCmd(), []string{"The session override applies after the stop.", "yoloctl box restart demo --agent-session=keep", "yoloctl box restart demo --agent-session=new", "yoloctl box restart demo --agent-session=unmanaged"}},
		{newAgentboxRecreateCmd(), []string{"The session override applies only to the launch during this recreation."}},
		{newSpaceStartCmd(), []string{"tries to start a session using the box’s agent session default."}},
		{newAgentboxSessionCmd(), []string{"Show the box’s agent session default, launch setting", "even without conversation tracking.", "when the launch used --agent-session=unmanaged"}},
	} {
		var out bytes.Buffer
		tc.cmd.SetOut(&out)
		if err := tc.cmd.Help(); err != nil {
			t.Fatal(err)
		}
		help := strings.Join(strings.Fields(out.String()), " ")
		for _, want := range tc.want {
			if strings.Count(help, want) != 1 {
				t.Errorf("%s help: expected %q once", tc.cmd.Use, want)
			}
		}
		for _, old := range []string{"restarting the box first if needed", "resume its conversation explicitly", "Untracked, manual, unsupported"} {
			if strings.Contains(help, old) {
				t.Errorf("%s help: stale %q", tc.cmd.Use, old)
			}
		}
	}
}
