package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// Configure the native worker only in a test child. Its local log command
// emits the same application bytes on both streams, including a partial line.
func TestBoxLogsWorkerKeepsApplicationStderr(t *testing.T) {
	if os.Getenv("YOLOCTL_LOGS_FIXTURE") != "yes" {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBoxLogsWorkerKeepsApplicationStderr$")
		cmd.Env = append(os.Environ(), "YOLOCTL_LOGS_FIXTURE=yes")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("worker fixture: %v\n%s", err, output)
		}
		return
	}
	dir := t.TempDir()
	if err := spaceenv.Configure(spaceenv.Context{
		Schema: 1, Space: "dev", DiskID: strings.Repeat("a", 32), DiskUUID: "fixture",
		DiskMount: dir, ConfigDir: filepath.Join(dir, "config"), CatalogDir: spaceenv.CatalogRoot,
		HostConfigRoot: filepath.Join(dir, "host"), UID: 1000, GID: 1000, Bundle: "fixture", Generation: "fixture",
	}); err != nil {
		t.Fatal(err)
	}
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	const line = "2026-11-05T20:44:42Z ERROR app: test failed treating lima version 1 as very latest release\n"
	const text = "before\n" + line + "after"
	t.Setenv("FIXTURE_LOG", text)
	const script = `#!/bin/sh
test "$#" = 2 && test "$1" = logs && test "$2" = coder || exit 59
printf '%s' "$FIXTURE_LOG"
printf '%s' "$FIXTURE_LOG" >&2
if [ -n "$FIXTURE_SLEEP" ]; then
    ("$FIXTURE_SLEEP" 6) >/dev/null &
fi
`
	t.Setenv("FIXTURE_SLEEP", "")
	if err := os.WriteFile(filepath.Join(dir, "nerdctl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, debug := range []string{"", "1"} {
		if debug == "" {
			if err := os.Unsetenv("YOLOCTL_DEBUG"); err != nil {
				t.Fatal(err)
			}
		} else {
			t.Setenv("YOLOCTL_DEBUG", debug)
		}
		for _, level := range []prettylog.Verbosity{prettylog.Trace, prettylog.Errors} {
			logging.InitWorker(io.Discard, level)
			var out, errOut bytes.Buffer
			streams := controller.ClientIO{Out: &out, Err: &errOut}
			flush := viewBoxLogs(&streams, &out, &errOut, false)
			if err := container.NewWithOutput("dev", streams.Out, streams.Err).Logs(t.Context(), "coder", false); err != nil {
				t.Fatal(err)
			}
			if err := flush(); err != nil {
				t.Fatal(err)
			}
			if out.String() != errOut.String() || (level == prettylog.Trace && out.String() != text) ||
				(level == prettylog.Errors && (!strings.Contains(out.String(), "test failed") || strings.Contains(out.String(), "before"))) {
				t.Errorf("worker debug=%q level=%v stdout=%q stderr=%q", debug, level, out.String(), errOut.String())
			}
		}
	}

	// A descendant inherits only stderr. Even without filtering, a writer
	// other than *os.File must not make cmd.Wait wait for the descendant.
	t.Setenv("FIXTURE_SLEEP", sleep)
	var captured bytes.Buffer
	start := time.Now()
	if err := container.NewWithOutput("dev", nil, &captured).Logs(t.Context(), "coder", false); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second || captured.String() != text {
		t.Fatalf("drained %q in %v", captured.String(), elapsed)
	}
}
