package tui

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/tui/yoloctlcli"
)

// This package's test binary must never run as yoloctl. Started with CLI
// arguments it would run the whole suite again, under a pane or a completion
// that can outlive the test, and that copy could start more. TestMain makes
// both launch seams refuse; a test that launches sets its own program, and
// the space-switch child mode sets the real ones explicitly.
var errTestLaunch = errors.New("this test sets no program; the test binary never runs as yoloctl")

func refuseTestLaunch() (string, error) { return "", errTestLaunch }

func refuseTestCompletion(context.Context, []string, string, []string) ([]yoloctlcli.Candidate, yoloctlcli.Directive) {
	return nil, 0
}

func TestUnsetProgramLaunchesNothing(t *testing.T) {
	if _, err := executable(); !errors.Is(err, errTestLaunch) {
		t.Fatalf("the default program is not refused: %v", err)
	}
	// Were the default the real completion, this environment would make
	// the child answer from TestMain's space-switch mode with "probe"
	// instead of running the suite again.
	env := append(os.Environ(), "YOLOCTL_SPACE_SWITCH_CHILD=1", config.SpaceEnv+"=probe")
	if items, _ := completeCLI(t.Context(), nil, "", env); items != nil {
		t.Fatalf("the default completion ran: %v", items)
	}
	m := newTestModel(t, 80, 24)
	if p := m.startPane([]string{"box", "attach", "coder"}, 10, 60); p != nil {
		p.Session.Close()
		t.Fatal("a pane started without a program")
	}
	if !strings.Contains(m.noticeText(), errTestLaunch.Error()) {
		t.Fatalf("the refusal is not reported: %q", m.noticeText())
	}
	if _, started := m.runConsoleCommand([]string{"box", "list"}); started || m.console.Busy() {
		t.Fatal("a palette command started without a program")
	}
}
