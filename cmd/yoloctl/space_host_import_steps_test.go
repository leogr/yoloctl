package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/leogr/yoloctl/pkg/prettylog/stepview"
)

// hostImportScreen runs an import on a terminal that also shows the steps
// block, and answers each question only after the block had time to redraw.
// It returns what the terminal received from the text start up to each answer.
func hostImportScreen(t *testing.T, archive string, questions [][3]string) ([]string, error) {
	t.Helper()
	master, slave, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = slave.Close() }()
	log := prettylog.New(slave, prettylog.Options{Format: prettylog.FormatPretty, Verbosity: prettylog.Normal})
	defer logging.SetLogger(log)()
	view := stepview.Install(log, slave, stepview.Options{Interval: 5 * time.Millisecond})
	defer view.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := newSpaceImportCmd()
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"restored", archive, "--backend", "lima"})
	cmd.SetIn(slave)
	cmd.SetOut(slave)
	cmd.SetErr(slave)

	output := make(chan string, 1024)
	go func() {
		defer close(output)
		buf := make([]byte, 32<<10)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				output <- string(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Execute() }()

	var shown []string
	for _, q := range questions {
		start, question, answer := q[0], q[1], q[2]
		screen := ""
		for !strings.Contains(screen, question) {
			select {
			case text := <-output:
				screen += text
			case err := <-done:
				t.Fatalf("import ended before %q: %v\n%s", question, err, screen)
			}
		}
		for redraw := time.After(100 * time.Millisecond); redraw != nil; {
			select {
			case text := <-output:
				screen += text
			case <-redraw:
				redraw = nil
			}
		}
		_, after, found := strings.Cut(screen, start)
		if !found {
			t.Fatalf("missing %q: %q", start, screen)
		}
		shown = append(shown, after)
		if _, err := io.WriteString(master, answer); err != nil {
			t.Fatal(err)
		}
	}
	for {
		select {
		case <-output:
		case err := <-done:
			return shown, err
		}
	}
}

// The steps block redraws its last rows, so it must leave the terminal to
// the import's questions and to the text they ask about.
func TestHostImportQuestionsStayOnScreen(t *testing.T) {
	fakeLima(t)
	project, _, err := canonicalizeMountArg(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive := hostArchiveFixture(t, project)
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := safepath.WriteFile(root, "capabilities/build.yaml", []byte("name: build\ngrants:\n  workdir:\n    write: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	bundle, err := layout.SpaceBundleDir("restored")
	if err != nil {
		t.Fatal(err)
	}
	// The first import stops after the choices are recorded.
	if err := os.MkdirAll(filepath.Join(bundle, "import-state.tar"), 0700); err != nil {
		t.Fatal(err)
	}
	const review, confirm, resume = "import review> ", "Apply these choices and restore the space? [y/N]: ", "Resume this host import with the recorded choices? [y/N]: "
	for _, run := range []struct {
		questions [][3]string
		want      string
	}{
		{[][3]string{{"Host definitions · review", review, "capability replace\n"}, {"", review, "recipe skip\n"}, {"", review, "apply\n"}, {"", confirm, "y\n"}}, "stage import state"},
		{[][3]string{{"Pending host import for restored", resume, "n\n"}}, "import canceled"},
	} {
		shown, err := hostImportScreen(t, archive, run.questions)
		if err == nil || !strings.Contains(err.Error(), run.want) {
			t.Fatalf("import ended with %v, want %q", err, run.want)
		}
		for i, text := range shown {
			if question := run.questions[i][1]; !strings.HasSuffix(text, question) || strings.Contains(text, "\x1b[") {
				t.Errorf("the steps block wrote over %q: %q", question, text)
			}
		}
	}
}
