package main

import (
	"context"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/markdownview"
	"github.com/spf13/cobra"
)

// box logs is one click on any declared box with an ID, stopped,
// privileged or the chat server.
func TestReadChips(t *testing.T) {
	for _, line := range []string{"box logs review", "box logs review --follow"} {
		for name, target := range map[string]runTarget{
			"running":     {Running: true},
			"stopped":     {Reason: runStopped},
			"privileged":  {Running: true, Privileged: true, Reason: runPrivileged},
			"chat server": {Running: true, Server: true, Reason: runServer},
		} {
			target.Name, target.ID = "review", testBoxID
			card := runCard(t, answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{target}}, nil), line, testDisk)
			if card.Label != "▶ Run · dev/review · 4f2a91c0" {
				t.Errorf("%s on a %s box: %+v", line, name, card)
			}
		}
	}
	if card := runCard(t, answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{{Name: "review", Reason: runNoID}}}, nil), "box logs review", testDisk); card.Label != "" {
		t.Fatalf("a read of a box without ID: %+v", card)
	}
	// Reads answering from several lookups by name stay Copy.
	for _, line := range []string{"box show review --json", "box inspect review", "box session review --json", "box diff review"} {
		card := runCard(t, answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{{Name: "review", ID: testBoxID, Running: true}}}, nil), line, testDisk)
		if card.Chip.Kind != markdownview.IntentNone {
			t.Errorf("%s offers a chip: %+v", line, card)
		}
	}
}

// presentedReadRoot is a yoloctl tree with one read command, wrapped as the
// CLI wraps every command; read is what that command does.
func presentedReadRoot(use string, read func(*cobra.Command) error) *cobra.Command {
	root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
	box := &cobra.Command{Use: "box"}
	c := &cobra.Command{Use: use, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, _ []string) error { return read(cmd) }}
	c.Flags().String("space", "work", "")
	c.Flags().Bool("json", false, "")
	c.Flags().Bool("follow", false, "")
	box.AddCommand(c)
	root.AddCommand(box)
	registerSpaceOperations(root)
	return root
}

// A chip's box logs streams the container its check read, by ID, and
// refuses a box without one.
func TestPresentedLogsStreamTheCheckedContainer(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previous := observeRunTargetsFn
	t.Cleanup(func() { observeRunTargetsFn = previous })
	const checked = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, tc := range []struct {
		name      string
		container string
		ok        bool
	}{{"with a container", checked, true}, {"without one", "", false}} {
		t.Run(tc.name, func(t *testing.T) {
			observeRunTargetsFn = func(context.Context, string, []string) ([]runTarget, error) {
				return []runTarget{{Name: "review", ID: testBoxID, container: tc.container}}, nil
			}
			streamed := ""
			root := presentedReadRoot("logs", func(cmd *cobra.Command) error {
				streamed = presentedContainer(cmd.Context())
				return nil
			})
			root.SetArgs([]string{"box", "logs", "review", "--space", "work", "--follow"})
			run := &controller.Present{Class: controller.PresentRun, DiskID: testDisk, BoxID: testBoxID}
			err := root.ExecuteContext(withPresentedRequest(t.Context(), run))
			if tc.ok && (err != nil || streamed != checked) || !tc.ok && (err == nil || !strings.Contains(err.Error(), "no container")) {
				t.Fatalf("streamed %q: %v", streamed, err)
			}
		})
	}
	// runBoxLogs streams that ID, never the name.
	logs := &recordingLogs{}
	ctx := context.WithValue(t.Context(), presentedContainerKey{}, checked)
	if err := runBoxLogs(ctx, "work", "review", true, logs); err != nil || logs.selector != checked {
		t.Fatalf("selector %q: %v", logs.selector, err)
	}
}

type recordingLogs struct{ selector string }

func (r *recordingLogs) Logs(_ context.Context, selector string, _ bool) error {
	r.selector = selector
	return nil
}

func (r *recordingLogs) ListQuiet(context.Context, string) ([]container.Container, error) {
	return nil, nil
}
