// archyAstra's and archyAstra2's review fixtures for B2b-2b 1dcbaab9, kept as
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

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/markdownview"
)

func TestPresenterReviewR3ReadByNameWithoutEnrollment(t *testing.T) {
	for _, id := range []string{"", testBoxID} {
		name := "no ID"
		if id != "" {
			name = "has ID"
		}
		t.Run(name, func(t *testing.T) {
			cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "none", Account: "none", ID: id}
			sessionViewFixture(t, cfg)
			_, text, err := runBoxSession(t)
			if err != nil || !strings.Contains(text, "Conversation: none (agentless box)") {
				t.Fatalf("ordinary session read: %s (%v)", text, err)
			}
			target := verdictRunTarget(boxstate.Box{Name: "coder", Declaration: boxstate.DeclarationDeclared, Config: cfg}, nil, nil)
			r := answeredRun(runTargetReply{DiskID: testDisk, Boxes: []runTarget{target}}, nil)
			r.windowSpace = "work"
			v := presenterView{root: newClientRootCmd(), space: "work", run: r}
			for _, read := range []string{"logs", "show", "inspect", "session", "diff"} {
				card, ok := v.commandsAt(testDisk)(markdownview.CommandFence{Argv: []string{"box", read, "coder"}})
				if !ok || card.Chip.Kind != markdownview.IntentRun {
					t.Errorf("box %s coder: no Run, note=%q", read, card.Note)
				}
			}
		})
	}
}

func TestPresenterReviewR3CopyWordsAndSourceKind(t *testing.T) {
	for _, c := range []struct {
		name               string
		sourceDir, destDir bool
	}{
		{"file-to-directory", false, true}, {"directory-to-file", true, false},
		{"file-to-file", false, false}, {"directory-to-directory", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			leaf := filepath.Join(dir, "results")
			var setup error
			if c.destDir {
				setup = os.Mkdir(leaf, 0700)
			} else {
				setup = os.WriteFile(leaf, []byte("original"), 0600)
			}
			if setup != nil {
				t.Fatal(setup)
			}
			argv := []string{"box", "cp", "review:/tmp/results", dir, "--overwrite", "--space", "dev"}
			d, err := presentRunForTUI(strings.Join(argv, " "), "dev", testDisk, testBoxID, controller.PresentConfirm, []string{warnHostFile})
			if err != nil {
				t.Fatal(err)
			}
			claim, err := decodePresent(strings.TrimPrefix(d.Env, presentEnv+"="))
			if err != nil {
				t.Fatal(err)
			}
			oldClaim, oldAllowed, oldStream := presented, boxCPAllowed, boxCPStream
			t.Cleanup(func() { presented, boxCPAllowed, boxCPStream = oldClaim, oldAllowed, oldStream })
			presented = &claim
			boxCPAllowed = func() error { return nil }
			boxCPStream = func(_ context.Context, _ string, _ boxFilesRequest, w, _ io.Writer) error {
				tw := tar.NewWriter(w)
				file := "results"
				if c.sourceDir {
					file = "results/report.txt"
				}
				if err := tw.WriteHeader(&tar.Header{Name: file, Mode: 0600, Size: 5}); err != nil {
					return err
				}
				if _, err := io.WriteString(tw, "after"); err != nil {
					return err
				}
				return tw.Close()
			}
			cmd := newAgentboxCPCmd()
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			cmd.SetArgs(argv[2:])
			copyErr := cmd.ExecuteContext(t.Context())
			words := strings.Join(d.Detail, " ")
			t.Logf("confirmation %q; copy result %v", words, copyErr)
			if c.sourceDir != c.destDir {
				if copyErr == nil {
					t.Fatal("expected source/destination kind mismatch")
				}
				if strings.HasPrefix(words, "Replaces the regular file") || strings.HasPrefix(words, "Merges into the existing directory") {
					t.Error("confirmation promises an effect the typed copy cannot perform")
				}
			} else if copyErr != nil {
				t.Fatal(copyErr)
			}
		})
	}
}
