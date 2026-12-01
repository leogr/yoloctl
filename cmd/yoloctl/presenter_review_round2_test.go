// archyAstra's and archyAstra2's review fixtures for B2b-2b e129fa71, kept as
// regression tests.

package main

import (
	"archive/tar"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/markdownview"
)

// The named-directory and contents spellings can both replace report.txt.
// The decision shown to the reader should describe that possible merge.
func TestPresenterReviewRound2NamedDirectoryCopyConfirmation(t *testing.T) {
	for _, contents := range []bool{false, true} {
		source := "review:/tmp/results"
		member := "results/report.txt"
		if contents {
			source += "/."
			member = "./report.txt"
		}
		t.Run(map[bool]string{false: "named", true: "contents"}[contents], func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "out", "results")
			if err := os.MkdirAll(target, 0700); err != nil {
				t.Fatal(err)
			}
			leaf := filepath.Join(target, "report.txt")
			if err := os.WriteFile(leaf, []byte("before"), 0600); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Dir(target)
			if contents {
				dest = target
			}
			line := "box cp " + source + " " + dest + " --overwrite --space dev"
			d, err := presentRunForTUI(line, "dev", testDisk, testBoxID, controller.PresentConfirm, []string{warnHostFile})
			if err != nil {
				t.Fatal(err)
			}
			c, err := decodePresent(strings.TrimPrefix(d.Env, presentEnv+"="))
			if err != nil {
				t.Fatal(err)
			}
			oldClaim, oldAllowed, oldStream := presented, boxCPAllowed, boxCPStream
			t.Cleanup(func() { presented, boxCPAllowed, boxCPStream = oldClaim, oldAllowed, oldStream })
			presented = &c
			boxCPAllowed = func() error { return nil }
			boxCPStream = func(_ context.Context, _ string, _ boxFilesRequest, out, _ io.Writer) error {
				tw := tar.NewWriter(out)
				if err := tw.WriteHeader(&tar.Header{Name: member, Mode: 0600, Size: 5}); err != nil {
					return err
				}
				if _, err := io.WriteString(tw, "after"); err != nil {
					return err
				}
				return tw.Close()
			}
			cmd := newAgentboxCPCmd()
			cmd.SetArgs([]string{source, dest, "--overwrite", "--space", "dev"})
			if err := cmd.ExecuteContext(t.Context()); err != nil {
				t.Fatal(err)
			}
			result, err := os.ReadFile(leaf)
			if err != nil || string(result) != "after" {
				t.Fatalf("copied leaf %q, err=%v", result, err)
			}
			words := strings.Join(d.Detail, " ")
			t.Logf("Confirm: %s. Already present out/results/report.txt now contains %q", words, result)
			if !strings.Contains(strings.ToLower(words), "merge") && !strings.Contains(strings.ToLower(words), "files") {
				t.Error("the reader is not told that files inside results may be replaced")
			}
		})
	}
}

// A host Follow keeps the window's source disk even while the selected
// space's controller is stopped. The two host inventory commands have no
// target box or target controller.
func TestPresenterReviewRound2HostListsWhenSelectedSpaceIsStopped(t *testing.T) {
	for _, line := range []string{"space list", "box list --all-spaces", "box list --space dev"} {
		t.Run(line, func(t *testing.T) {
			card := runCard(t, stoppedRun(), line, testDisk)
			t.Logf("%s -> label=%q note=%q", line, card.Label, card.Note)
			if line == "box list --space dev" {
				if card.Chip.Kind != markdownview.IntentNone {
					t.Error("space-specific list should remain unavailable")
				}
			} else if card.Label != "⚠ Confirm · every space on this host" {
				t.Error("missing host-wide confirmation")
			}
		})
	}
}
