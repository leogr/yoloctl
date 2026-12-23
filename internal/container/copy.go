package container

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strings"

	vmhost "github.com/leogr/yoloctl/internal/vm"
)

// CopyArchive exports the selected retained container, including a stopped
// snapshot. Only a full CID is accepted: removal never switches to a new box.
// The caller verifies ownership immediately before this command. No task is
// started, no mount grant is added, and stdout is the producer's unchanged tar.
func (c *Client) CopyArchive(ctx context.Context, cid, source string, out io.Writer) error {
	if err := ValidateContainerID(cid); err != nil {
		return err
	}
	if source == "" || strings.ContainsRune(source, 0) {
		return errors.New("copy needs a container source path")
	}
	cmd := c.command(ctx, "sudo", "nerdctl", "cp", "--", cid+":"+source, "-")
	cmd.Stdout = out
	notices := &tarNotices{out: c.stderr}
	err := vmhost.RunWithFilteredStderr(cmd, notices)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && notices.changed != nil {
		return nil
	}
	notices.flush()
	return err
}

// tarChanged is nerdctl's report of tar's status 1: files changed, grew or went
// away while tar read them. The archive is complete, and tar has named them.
// Every other tar failure has another status.
var tarChanged = regexp.MustCompile(`^time="[^"]*" level=fatal msg="failed to wait \[[^ ]*tar -C .* -c -f - .*\]: exit status 1"\n?$`)

// tarNotices passes complete lines on and holds back a tarChanged report.
type tarNotices struct {
	out     io.Writer
	line    []byte
	changed []byte
}

func (w *tarNotices) Write(p []byte) (int, error) {
	for rest := p; len(rest) > 0; {
		n := bytes.IndexByte(rest, '\n') + 1
		if n == 0 {
			w.line = append(w.line, rest...)
			break
		}
		w.line, rest = append(w.line, rest[:n]...), rest[n:]
		if tarChanged.Match(w.line) {
			w.changed, w.line = w.line, nil
			continue
		}
		w.flush()
	}
	return len(p), nil
}

func (w *tarNotices) flush() {
	if w.out != nil {
		_, _ = w.out.Write(append(w.changed, w.line...))
	}
	w.changed, w.line = nil, nil
}
