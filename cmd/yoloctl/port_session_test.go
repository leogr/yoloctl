package main

import (
	"io"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/spf13/cobra"
)

// Both port commands reconcile the box. When that creates or replaces an
// agent container they print the reconcile summary, request the session once
// and never claim a no-op; a port change on an in-sync box starts nothing.
func TestPortCommandsRequestTheSessionOnAllocation(t *testing.T) {
	for _, tc := range []struct {
		name, command, mapping string
		missing                bool
		sessions               int
		want, absent           string
	}{
		{name: "unforward absent mapping, missing container", command: "unforward", mapping: "3000:3000", missing: true, sessions: 1,
			want: "box coder: container created", absent: "nothing to do"},
		{name: "unforward absent mapping, in sync", command: "unforward", mapping: "3000:3000",
			want: "no forward 3000:3000 on coder; nothing to do"},
		{name: "forward, missing container", command: "forward", mapping: "3000:3000", missing: true, sessions: 1,
			want: "forwarded published:3000 -> coder:3000", absent: "already forwarded"},
		{name: "forward, in sync", command: "forward", mapping: "3000:3000",
			want: "forwarded published:3000 -> coder:3000"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReplacementFixture(t)
			if tc.missing {
				f.actual = agentbox.ActualState{}
			} else {
				f.inSync()
			}
			var cmd *cobra.Command
			if tc.command == "forward" {
				cmd = newPortForwardCmd()
			} else {
				cmd = newPortUnforwardCmd()
			}
			cmd.SetArgs([]string{"coder", tc.mapping, "--space", "work"})
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			err := cmd.ExecuteContext(held(t.Context()))
			notices := f.notices.String()
			if err != nil || f.sessions != tc.sessions || !strings.Contains(notices, tc.want) || tc.absent != "" && strings.Contains(notices, tc.absent) {
				t.Fatalf("sessions=%d calls=%v: %v\n%s", f.sessions, f.inner.calls, err, notices)
			}
		})
	}
}
