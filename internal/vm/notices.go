package vm

import (
	"context"
	"io"
	"os/exec"

	"github.com/leogr/yoloctl/internal/lima"
)

// GuestNotices sends diagnostics to the caller's chosen destination.
// Both transports and local commands use the same warning policy, even for
// captured text without a command. The additional upgrade rule applies
// only to the matching launcher and instance.
type GuestNotices struct {
	dst io.Writer
}

func Notices(dst io.Writer) GuestNotices {
	return GuestNotices{dst: dst}
}

// Run streams ordinary command diagnostics and preserves the child status.
func (n GuestNotices) Run(cmd *exec.Cmd) error {
	return lima.RunWithFilteredStderr(cmd, n.dst)
}

// Attach is for a caller that owns Start and Wait. Call the returned
// function after Wait to finish draining the diagnostic pipe.
func (n GuestNotices) Attach(ctx context.Context, cmd *exec.Cmd) func() {
	return lima.AttachFilteredStderrContext(ctx, cmd, n.dst, nil)
}

func (n GuestNotices) Show(raw string) {
	lima.WriteFilteredStderr(n.dst, raw)
}

func NoticeText(raw string) string {
	return lima.FilterStderrText(raw)
}

func CommandNoticeText(ctx context.Context, cmd *exec.Cmd, raw string) string {
	return lima.FilterCommandStderr(ctx, cmd, raw)
}

// Guest tools preserve all diagnostics except the scoped upgrade message.
// AttachTool leaves stdout to the caller. RunTool combines both streams.
// ToolCapture processes stderr before a caller truncates its diagnostic.
func (n GuestNotices) AttachTool(ctx context.Context, cmd *exec.Cmd) func() {
	return lima.AttachDiagnosticStderr(ctx, cmd, n.dst)
}

func (n GuestNotices) RunTool(ctx context.Context, cmd *exec.Cmd) error {
	return lima.RunWithDiagnosticOutput(ctx, cmd, n.dst)
}

func (n GuestNotices) ToolCapture(ctx context.Context, cmd *exec.Cmd) (io.Writer, func()) {
	return lima.DiagnosticWriter(ctx, cmd, n.dst)
}

// RunApplication preserves application stderr byte for byte, even when a
// line looks like a launcher notice. It retains the same owned pipe.
func RunApplication(cmd *exec.Cmd, stderr io.Writer) error {
	return lima.RunWithRawStderr(cmd, stderr)
}
