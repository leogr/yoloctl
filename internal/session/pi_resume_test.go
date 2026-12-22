package session

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestHolderRecordsPiResumeValidatorRefusal(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	flag := "--" + PiResumeValidatorFlag(token)
	for _, tc := range []struct {
		name, output string
		code         int
		refusal      PiResumeRefusal
	}{
		{"missing validator", "Pi resume validator is missing or unreadable: " + flag, 1, PiResumeValidator},
		{"rejected flag", "\x1b[31mError: Unknown option: " + flag + "\x1b[0m", 1, PiResumeValidator},
		{"plural rejection", "Error: Unknown options: --other, " + flag, 1, PiResumeValidator},
		{"unverified conversation", "\x1b[?2026hfixture\r\n" + piResumeUnverifiedLine, 1, PiResumeUnverified},
		{"wrong launch", "Error: Unknown option: --" + PiResumeValidatorFlag(strings.Repeat("a", 32)), 1, ""},
		{"unrelated same exit", "Error: Pi could not start", 1, ""},
		{"former exit collision", "Error: Pi could not start", 78, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts, _ := testPaths(t)
			opts.LaunchToken, opts.PiResumeSpace = token, "other-space"
			sandbox := startFakeSandbox(t, opts.SSHSocket)
			done := runHolderAsync(t.Context(), opts)
			<-sandbox.started
			client := attachWhenReady(t, opts.AttachSocket)
			sandbox.emit("fixture ready\r\n")
			waitFor(t, "attached client", func() bool {
				return strings.Contains(client.output(), "fixture ready")
			})
			sandbox.emit(tc.output + "\r\n")
			sandbox.exit(tc.code)
			result := <-done
			if result.err != nil || result.status != tc.code {
				t.Fatalf("holder exit: %+v", result)
			}
			var exit *ExitError
			if err := <-client.done; !errors.As(err, &exit) || exit.Status != tc.code {
				t.Fatalf("attachment exit: %v", err)
			}
			record, err := readSessionFile[Tombstone](opts.TombstonePath)
			if err != nil || record.LaunchToken != token || record.PiResumeRefusal != tc.refusal {
				t.Fatalf("tombstone = %+v, %v", record, err)
			}
			if got, want := strings.Contains(client.output(), "yoloctl box recreate box --space other-space"), tc.refusal == PiResumeValidator; got != want {
				t.Fatalf("repair displayed = %t, want %t in %q", got, want, client.output())
			}
		})
	}
}

func TestManagedPiResumeRefusalSurvivesFinalRedraw(t *testing.T) {
	opts, _ := testPaths(t)
	opts.LaunchToken = "0123456789abcdef0123456789abcdef"
	opts.PiResumeSpace = "other-space"
	opts.Cols = 132
	sandbox := startFakeSandbox(t, opts.SSHSocket)
	done := runHolderAsync(t.Context(), opts)
	<-sandbox.started
	raw := attachWhenReady(t, opts.AttachSocket)
	sandbox.emit("INITIAL_FRAME\r\n")
	waitFor(t, "initial terminal output", func() bool {
		return strings.Contains(raw.output(), "INITIAL_FRAME")
	})
	conn, err := net.Dial("unix", opts.AttachSocket)
	if err != nil {
		t.Fatal(err)
	}
	view := attachScreenConn(t, conn)
	view.mu.Lock()
	initial, err := view.vt.Lines(false, true, 0, int(opts.Rows))
	view.mu.Unlock()
	if err != nil || !strings.Contains(strings.Join(initial, "\n"), "INITIAL_FRAME") {
		t.Fatalf("managed view did not restore the initial snapshot: %q, %v", initial, err)
	}

	sandbox.emit(piResumeUnverifiedLine + "\r\n\x1b[?2026h\x1b[2;1H\x1b[JLAST_APP_FRAME\r\n")
	sandbox.exit(1)
	var viewErr error
	select {
	case viewErr = <-view.done:
		view.done <- viewErr
	case <-time.After(2 * time.Minute):
		t.Fatal("managed view did not exit")
	}
	for _, err := range []error{viewErr, raw.wait(t)} {
		var exit *ExitError
		if !errors.As(err, &exit) || exit.Status != 1 {
			t.Fatalf("attachment exit = %v, want status 1", err)
		}
	}
	if result := <-done; result.err != nil || result.status != 1 {
		t.Fatalf("holder exit: %+v", result)
	}

	view.mu.Lock()
	final, err := view.vt.Lines(false, true, 0, int(opts.Rows))
	held := view.vt.Mode(2026)
	view.mu.Unlock()
	grid := strings.Join(final, "\n")
	const command = "yoloctl box restart box --space other-space --agent-session=new"
	if err != nil || held || !strings.Contains(grid, "LAST_APP_FRAME") ||
		strings.Count(grid, "Could not verify the saved Pi conversation.") != 1 ||
		strings.Count(grid, command) != 1 {
		t.Fatalf("managed view lost the final refusal or redraw: held=%v, grid=%q, err=%v", held, grid, err)
	}
	if out := raw.output(); strings.Count(out, piResumeUnverifiedLine) != 1 || strings.Contains(out, command) {
		t.Fatalf("passthrough refusal changed or duplicated: %q", out)
	}
}
