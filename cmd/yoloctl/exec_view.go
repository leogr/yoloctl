package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/muesli/cancelreader"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

type execOutputKey struct{}

// A viewer or completer can only connect to a running controller. In
// particular it cannot take the managed attach's VM compatibility offer.
type execViewTargetKey struct{}

func execTargetOf(ctx context.Context, b boxstate.Box) (controller.ExecTarget, error) {
	if b.Runtime == boxstate.RuntimeUnavailable || b.Runtime == boxstate.RuntimeUnknown {
		return controller.ExecTarget{}, errors.New("box runtime unavailable")
	}
	if b.Runtime != boxstate.RuntimeRunning {
		return controller.ExecTarget{}, nil
	}
	details, err := container.New(b.Space).Inspect(ctx, b.Name)
	if err != nil {
		return controller.ExecTarget{}, err
	}
	run := runIdentityOf(details)
	if !run.Valid() || b.Config == nil || b.Container == nil || b.Container.ID == "" || !strings.HasPrefix(run.ContainerID, b.Container.ID) {
		return controller.ExecTarget{}, errors.New("running box identity changed during inspection")
	}
	return controller.ExecTarget{Declaration: b.Config.ID, Container: run.ContainerID, Started: run.StartedAt, PID: run.PID}, nil
}

func inspectExecTarget(ctx context.Context, space, box string) (controller.ExecTarget, error) {
	b, err := newBoxStateResolver().ResolveOne(ctx, space, box, boxstate.RuntimeInventory)
	if err != nil {
		return controller.ExecTarget{}, err
	}
	if b.Declaration != boxstate.DeclarationDeclared {
		return controller.ExecTarget{}, fmt.Errorf("box %q has no valid declaration", box)
	}
	return execTargetOf(ctx, b)
}

func checkExecTarget(ctx context.Context, p controller.Principal, space, box string, use func(controller.ExecTarget) error) error {
	if err := validateAgentboxName(box); err != nil {
		return err
	}
	unlock, err := spacelock.Acquire(ctx, space, false)
	if err != nil {
		return err
	}
	defer unlock()
	ctx = withControllerPrincipal(ctx, p)
	ctx = context.WithValue(ctx, spaceReleaseKey{}, func() error { unlock(); return nil })
	if err := guardOperatorChatExecution(ctx, space, box); err != nil {
		return err
	}
	target, err := inspectExecTarget(ctx, space, box)
	if err != nil {
		return err
	}
	return use(target)
}

type execPayloadWriter struct {
	wire *controller.Wire
	kind string
}

func (w execPayloadWriter) Write(data []byte) (int, error) {
	for sent := 0; sent < len(data); {
		size := min(32768, len(data)-sent)
		if err := w.wire.Write(controller.Frame{Type: w.kind, Data: data[sent : sent+size]}); err != nil {
			return sent, err
		}
		sent += size
	}
	return len(data), nil
}

func execAttachOptions(cmd *cobra.Command) (string, bool, error) {
	id, _ := cmd.Flags().GetString("exec")
	interactive, _ := cmd.Flags().GetBool("interactive")
	if id == "" {
		if cmd.Flags().Changed("exec") {
			return "", false, asUserError(errors.New("--exec requires an exec ID from box session"))
		}
		if cmd.Flags().Changed("interactive") {
			return "", false, asUserError(errors.New("--interactive requires --exec"))
		}
		return "", false, nil
	}
	if cmd.Flags().Changed(sessionFlag) {
		return "", false, asUserError(errors.New("Remove --agent-session when attaching to an exec.")) //nolint:staticcheck // approved sentence
	}
	managed := []string{"no-autoupdate", "passthrough", "box-use", chatViewFlag, "chat-holder", "chat-allow-start", "chat-generation"}
	managed = append(managed, chatAttachIdentityFlags...)
	managed = append(managed, chatAttachSessionFlags...)
	for _, name := range managed {
		if cmd.Flags().Changed(name) {
			return "", false, asUserError(fmt.Errorf("--exec cannot be combined with --%s", name))
		}
	}
	if presented != nil || presentedRequest(cmd.Context()) != nil {
		return "", false, asUserError(errors.New("exec attachment must be opened from the CLI or palette"))
	}
	return id, interactive, nil
}

func completeExecID(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	const none = cobra.ShellCompDirectiveNoFileComp
	if len(args) != 1 || cmd.Root().Annotations["controller-client"] != "true" {
		return nil, none
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Second)
	defer cancel()
	target, err := selectCompletionTarget(context.WithValue(ctx, execViewTargetKey{}, true), cmd)
	if err != nil {
		return nil, none
	}
	var raw bytes.Buffer
	req := controller.Request{ID: rand.Text(), Method: controller.ExecListMethod, Space: target.Space, Args: args, Dash: -1}
	if err := target.Call(ctx, req, controller.ClientIO{Out: &raw}); err != nil {
		return nil, none
	}
	var list []controller.ExecInfo
	if json.Unmarshal(raw.Bytes(), &list) != nil {
		return nil, none
	}
	var result []string
	for _, e := range list {
		if strings.HasPrefix(e.ID, prefix) {
			result = append(result, e.ID)
		}
	}
	return result, none
}

func callExecAttachment(cmd *cobra.Command, target controllerTarget, box, id string, interactive bool) error {
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	view, err := termio.InheritedView()
	if err != nil {
		return err
	}
	if view != nil {
		_ = view.Close()
	}
	req := controller.Request{ID: rand.Text(), Method: controller.ExecAttachMethod, Space: target.Space, Args: []string{box, id}, Dash: -1}
	streams := controller.ClientIO{Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr()}
	stdoutTTY, stderrTTY := execTTY(streams.Out), execTTY(streams.Err)
	displays := []*execDisplay{}
	if stdoutTTY != nil {
		displays = append(displays, stdoutTTY)
	}
	if stderrTTY != nil {
		if stdoutTTY != nil && os.SameFile(stdoutTTY.device, stderrTTY.device) {
			stderrTTY = stdoutTTY
		} else {
			displays = append(displays, stderrTTY)
		}
	}
	if interactive {
		req.Flags = map[string][]string{"interactive": {"true"}}
		streams.In = cmd.InOrStdin()
		if input, ok := streams.In.(*os.File); ok && term.IsTerminal(int(input.Fd())) {
			state, err := term.MakeRaw(int(input.Fd()))
			if err != nil {
				return err
			}
			defer func() { _ = term.Restore(int(input.Fd()), state) }()
			reader, err := cancelreader.NewReader(input)
			if err != nil {
				return err
			}
			defer func() { reader.Cancel(); _ = reader.Close() }()
			streams.In = reader
		}
	} else if input, ok := cmd.InOrStdin().(*os.File); ok && len(displays) > 0 && term.IsTerminal(int(input.Fd())) {
		restore, err := termio.MakeRawWithSignals(int(input.Fd()))
		if err != nil {
			return err
		}
		defer func() { _ = restore() }()
	}
	signals := make(chan int, 4)
	stopSignals := forwardCommandSignals(ctx, signals)
	defer stopSignals()
	go func() {
		select {
		case <-ctx.Done():
		case <-signals:
			cancel()
		}
	}()
	var displayMu sync.Mutex
	if len(displays) > 0 {
		resize := make(chan os.Signal, 1)
		signal.Notify(resize, syscall.SIGWINCH)
		defer signal.Stop(resize)
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			for {
				select {
				case <-ctx.Done():
					return
				case <-resize:
					displayMu.Lock()
					for _, d := range displays {
						if d.vt != nil {
							_ = d.paint()
						}
					}
					displayMu.Unlock()
				}
			}
		}()
		defer func() {
			cancel()
			<-stopped
			for _, d := range displays {
				d.close()
			}
		}()
	}
	streams.ExecView = func(f controller.Frame) error {
		displayMu.Lock()
		defer displayMu.Unlock()
		switch f.Type {
		case "exec-ready":
			for _, d := range displays {
				if err := d.open(f); err != nil {
					return err
				}
			}
		case "exec-size":
			for _, d := range displays {
				if d.vt != nil && f.Rows > 0 && f.Cols > 0 {
					if err := d.vt.Resize(int(f.Rows), int(f.Cols)); err != nil {
						return err
					}
					if err := d.paint(); err != nil {
						return err
					}
				}
			}
		case "exec-out", "exec-err":
			dst, display := streams.Out, stdoutTTY
			if f.Type == "exec-err" {
				dst, display = streams.Err, stderrTTY
			}
			if display != nil {
				return display.write(f.Data)
			}
			_, err := dst.Write(f.Data)
			return err
		}
		return nil
	}
	err = target.Call(ctx, req, streams)
	if ctx.Err() != nil {
		return nil
	}
	var result *controller.ExitError
	if errors.As(err, &result) && result.Message == "" {
		cmd.SilenceErrors = true
	}
	return err
}

type execDisplay struct {
	out     *os.File
	device  os.FileInfo
	vt      *terminal.Terminal
	vtInput io.Writer
	note    string
}

func execTTY(w io.Writer) *execDisplay {
	f, ok := w.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return nil
	}
	device, err := f.Stat()
	if err != nil {
		return nil
	}
	return &execDisplay{out: f, device: device}
}

func (d *execDisplay) open(f controller.Frame) error {
	cols, rows, err := term.GetSize(int(d.out.Fd()))
	if err != nil {
		return err
	}
	if f.Rows > 0 && f.Cols > 0 {
		cols, rows = int(f.Cols), int(f.Rows)
	}
	d.vt, err = terminal.New(max(1, rows), max(1, cols), 0, nil)
	if err != nil {
		return err
	}
	d.vtInput = d.vt
	if !f.PTY {
		// A pipe has no terminal driver to return the cursor on LF.
		d.vtInput = &rawTerminalStderr{out: d.vt}
	}
	d.note = f.Error
	return d.paint()
}

func (d *execDisplay) close() {
	if d.vt != nil {
		_ = d.vt.Close()
		_, _ = io.WriteString(d.out, "\x1b[?25h\x1b[0m\r\n")
	}
}

func (d *execDisplay) write(data []byte) error {
	if d.vt == nil {
		return errors.New("exec output arrived before its view was ready")
	}
	clean, err := d.vt.FilterPassthrough(data)
	if err != nil {
		return err
	}
	if _, err = d.vtInput.Write(clean); err != nil {
		return err
	}
	return d.paint()
}

func (d *execDisplay) paint() error {
	cols, rows, err := term.GetSize(int(d.out.Fd()))
	if err != nil {
		return err
	}
	if cols <= 0 || rows <= 0 {
		return nil
	}
	frame, err := d.vt.Frame(false)
	if err != nil {
		return err
	}
	var screen strings.Builder
	screen.WriteString("\x1b[?25l\x1b[H\x1b[0m\x1b[2J")
	offset := max(0, frame.Cursor.Y-max(0, rows-2))
	end := min(len(frame.Lines), offset+max(0, rows-1))
	for i := offset; i < end; i++ {
		fmt.Fprintf(&screen, "\x1b[%d;1H%s", i-offset+1, ansi.Truncate(frame.Lines[i], cols, ""))
	}
	fmt.Fprintf(&screen, "\x1b[%d;1H\x1b[0m%s", rows, ansi.Truncate(d.note, cols, ""))
	if frame.Cursor.Visible && frame.Cursor.X < cols && frame.Cursor.Y >= offset && frame.Cursor.Y < end {
		fmt.Fprintf(&screen, "\x1b[%d;%dH\x1b[?25h", frame.Cursor.Y-offset+1, frame.Cursor.X+1)
	}
	_, err = io.WriteString(d.out, screen.String())
	return err
}
