package tui

import (
	"strings"
	"testing"
)

func TestActivityOpensATab(t *testing.T) {
	for _, tc := range []struct {
		args []string
		live bool
	}{
		{[]string{"activity"}, true},
		{[]string{"activity", "dev"}, true},
		{[]string{"activity", "dev", "--operation", "op-1"}, true},
		{[]string{"activity", "--help"}, false},
		{[]string{"activity", "-h"}, false},
		// The trial's subcommand is gone.
		{[]string{"space", "activity", "dev"}, false},
	} {
		if got := opensLiveSurface(tc.args); got != tc.live {
			t.Errorf("%v: got %v want %v", tc.args, got, tc.live)
		}
	}
}

func TestActivityTabIsFoundAgainAndReopens(t *testing.T) {
	resolve := func() (string, error) { return "dev", nil }
	for _, c := range []struct{ in, want []string }{
		{[]string{"activity"}, []string{"activity", "dev"}},
		{[]string{"activity", "--operation", "op-1"}, []string{"activity", "--operation", "op-1", "dev"}},
		{[]string{"activity", "other"}, []string{"activity", "other"}},
	} {
		if got := pinReopenArgs(c.in, resolve); strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("%v pinned to %v, want %v", c.in, got, c.want)
		}
	}
	if !reusableView([]string{"activity", "dev"}) {
		t.Error("a typed activity line does not bring its open tab forward")
	}
	if action, ok := viewEndAction([]string{"activity", "dev"}); !ok || action.label != " Reopen " {
		t.Errorf("an ended activity tab offers %+v %v", action, ok)
	}
	for _, args := range [][]string{{"activity"}, {"activity", "a", "b"}, {"activity", "--help"}} {
		if _, ok := viewEndAction(args); ok {
			t.Errorf("%v offers a reopen", args)
		}
	}
}
