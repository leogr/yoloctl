package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"golang.org/x/sys/unix"
)

// stopWorkloadRecords gives the stop-workloads helper its record stream: the
// original standard output, close-on-exec so no child holds it. File
// descriptor 1 itself then points at /dev/null, so container engine output and
// any other stray write can never land inside the binary record stream; the
// host discarded that output before this stream existed.
func stopWorkloadRecords() (*os.File, error) {
	fd, err := unix.FcntlInt(1, unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return nil, err
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	defer func() { _ = null.Close() }()
	if err := unix.Dup2(int(null.Fd()), 1); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), "stop-workloads records"), nil
}

// stopWorkloadsRequest is the stop-workloads helper's optional stdin. Progress
// asks for one step record per stopped box on stdout; without it (or from an
// older host, which sends nothing) the helper keeps its stderr notices.
type stopWorkloadsRequest struct {
	// Export uses the existing inventory to check schema before the first
	// stop. Ordinary shutdown must still be able to stop every box.
	Export   bool `json:"export,omitempty"`
	Progress bool `json:"progress,omitempty"`
}

// run stops the space's boxes and saves their last reports. Saving needs the
// native space guard: hold tries it once and returns a context without it when
// another operation has it. The boxes stop either way; the guard is then tried
// once more, for the reports alone. Waiting for it would wait for that
// operation.
func (req stopWorkloadsRequest) run(ctx context.Context, space string, hold func(context.Context) (context.Context, func()), notice io.Writer, steps *prettylog.Logger) error {
	held, release := hold(ctx)
	defer release()
	boxes, err := resolveTeardownBoxes(held, space)
	if err != nil {
		return err
	}
	err = req.stop(held, space, boxes, notice, steps)
	if spaceOperationHeld(held) {
		return err
	}
	late, releaseLate := hold(ctx)
	defer releaseLate()
	late = withShutdownCatalog(late)
	for _, box := range boxes {
		saveLastReports(late, space, box, err == nil)
	}
	return err
}

func (req stopWorkloadsRequest) stop(ctx context.Context, space string, boxes []boxstate.Box, notice io.Writer, steps *prettylog.Logger) error {
	if req.Export {
		if err := checkExportSchema(space, boxes); err != nil {
			return err
		}
	}
	return stopSpaceBoxes(withShutdownCatalog(ctx), space, boxes, notice, steps)
}

// withShutdownCatalog serves the drained helper, which has no worker channel:
// the already published account catalog is read at most once, if a locked
// report fold needs it.
func withShutdownCatalog(ctx context.Context) context.Context {
	native := spaceenv.Current()
	if native == nil || !spaceOperationHeld(ctx) {
		return ctx
	}
	return context.WithValue(ctx, stopAgyStateKey{}, sync.OnceValues(func() (*modelcatalog.AgyState, error) {
		return modelcatalog.OpenAgyState(filepath.Join(native.DiskMount, ".controller"))
	}))
}

func readStopWorkloadsRequest(r io.Reader) (stopWorkloadsRequest, error) {
	var req stopWorkloadsRequest
	raw, err := io.ReadAll(io.LimitReader(r, 4096))
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return req, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return req, dec.Decode(&req)
}

// endStopStep ends one box's stop step with what is known: done (a container
// already gone counts as stopped, as for teardown), unknown when the native
// stop was not acknowledged, failed otherwise. A nil step does nothing.
func endStopStep(step *prettylog.Step, err error) {
	var uncertain *agentbox.NativeEffectsUncertain
	switch {
	case step == nil:
	case err == nil:
		step.Done()
	case errors.As(err, &uncertain) || cliUncertain(err):
		step.Unknown(err)
	default:
		step.Fail(err)
	}
}

// runStopWorkloads runs the VM's root-only stop-workloads helper. With
// progress (explicit export --stop and space stop), each box it stops is shown
// as a step inside the caller's current step; otherwise, as for destroy and
// recreate, its output stays as it was. The helper's exit status alone decides
// the result; the steps are presentation. An older helper ignores the request
// and keeps its stderr notices. Nothing is retried.
func runStopWorkloads(ctx context.Context, space string, errw io.Writer, req stopWorkloadsRequest) error {
	if !req.Progress {
		return nativeInfrastructure(ctx, space, "stop-workloads", req, io.Discard, errw)
	}
	parent := ""
	if step, ok := ctx.Value(cliStepContextKey{}).(*prettylog.Step); ok {
		parent = step.ID()
	}
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := relayStopRecords(ctx, pr, parent, stopRecordSink(errw)); err != nil {
			cliWarn(logging.Host, "box stop progress is not shown: %v", err)
		}
	}()
	err := nativeInfrastructure(ctx, space, "stop-workloads", req, pw, errw)
	_ = pw.Close()
	<-done
	return err
}

// stopRecordSink shows records where the command's stderr goes, as the
// controller's relayed records are (controller.clientLogStreams).
func stopRecordSink(errw io.Writer) controller.LogSink {
	if f, ok := errw.(*os.File); ok && f == os.Stderr {
		return controller.HostLogSink()
	}
	return prettylog.New(errw, logging.Presentation(prettylog.Options{Format: prettylog.FormatPlain, Verbosity: logging.Verbosity(), GroupStepCompletions: true}))
}

// relayStopRecords hands each record to sink, placing the helper's root steps
// under parent. A stream it cannot read is drained, so the helper never blocks
// on its output, and the read error is returned for one warning. A step that
// started but whose end never arrived is ended as unknown: a cut stream never
// turns a started stop into a reported success.
func relayStopRecords(ctx context.Context, r io.Reader, parent string, sink controller.LogSink) (err error) {
	open := map[string]slog.Record{}
	var order []string
	defer func() {
		for _, id := range order {
			start, ok := open[id]
			if !ok {
				continue
			}
			end := slog.NewRecord(time.Now(), slog.LevelWarn, start.Message, 0)
			end.AddAttrs(slog.String(prettylog.KeyStep, id))
			if p := prettylog.StructureOf(start).Parent; p != "" {
				end.AddAttrs(slog.String(prettylog.KeyParent, p))
			}
			end.AddAttrs(slog.String(prettylog.KeyState, string(prettylog.StepUnknown)),
				prettylog.Err(errors.New("its result did not arrive; the command's own result decides")))
			_ = sink.Handle(ctx, end)
		}
	}()
	reader := prettylog.NewWireReader(r)
	for {
		rec, err := reader.Next()
		if err == io.EOF { // only the bare end is clean; a decode error can wrap io.EOF
			return nil
		}
		if err != nil {
			_, _ = io.Copy(io.Discard, r)
			return err
		}
		st := prettylog.StructureOf(rec)
		if parent != "" && st.State != "" && st.Parent == "" {
			rec.AddAttrs(slog.String(prettylog.KeyParent, parent)) // the last parent wins
		}
		switch {
		case st.State == string(prettylog.StepRunning):
			if _, seen := open[st.Step]; !seen {
				order = append(order, st.Step)
			}
			open[st.Step] = rec
		case st.State != "":
			delete(open, st.Step)
		}
		_ = sink.Handle(ctx, rec)
	}
}
