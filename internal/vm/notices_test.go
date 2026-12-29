package vm

import (
	"bytes"
	"errors"
	"os/exec"
	"testing"
)

// The same bytes mean different things on the three routes. A shell stands
// in for a transport other than limactl, which still gets the warning policy.
func TestGuestOutputRoles(t *testing.T) {
	t.Setenv("YOLOCTL_DEBUG", "")
	const warning = "treating lima version 1 as very latest release\n"
	const failure = "failed without a newline"
	for _, tc := range []struct {
		role string
		want string
	}{
		{"notice", failure},
		{"guest tool", warning + failure},
		{"application", warning + failure},
	} {
		t.Run(tc.role, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "sh", "-c", `printf '%s' "$1" >&2; exit 17`, "test", warning+failure)
			var out bytes.Buffer
			var err error
			switch tc.role {
			case "notice":
				err = Notices(&out).Run(cmd)
			case "guest tool":
				err = Notices(&out).RunTool(t.Context(), cmd)
			case "application":
				err = RunApplication(cmd, &out)
			}
			var status *exec.ExitError
			if !errors.As(err, &status) || status.ExitCode() != 17 || out.String() != tc.want {
				t.Fatalf("exit %v, output %q, want status 17 and %q", err, out.String(), tc.want)
			}
		})
	}
}
