package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

func TestStartupExitReview2RecordedEarlyExitAtCLI(t *testing.T) {
	for _, mode := range []string{"plain", "box-use", "host-plain", "host-box-use"} {
		for _, status := range []int{0, 23} {
			t.Run(fmt.Sprintf("%s/%d", mode, status), func(t *testing.T) {
				t.Setenv("XDG_CONFIG_HOME", t.TempDir())
				engine := startupExitEngine(t, "", tombstoneRecord(strconv.Itoa(status), startupToken))
				hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "dev", Generation: "gen"}
				server := controller.Server{Hello: hello, Operations: controllerOperations, Receipts: controller.Receipts{Dir: t.TempDir()}}
				server.Execute = func(ctx context.Context, _ controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
					if req.Method != "box.attach" {
						return 2, fmt.Errorf("unexpected request %s", req.Method)
					}
					var wire bytes.Buffer
					log := prettylog.New(&wire, prettylog.Options{Format: prettylog.FormatWire, Verbosity: prettylog.Normal})
					restore := logging.SetLogger(log)
					e, ok := startupExitResult(waitForAttachSocket(ctx, engine, "coder", startupToken))
					e = finishMissingBoxWorker(log, e)
					closeErr := log.Close()
					restore()
					if !ok || closeErr != nil {
						return 2, fmt.Errorf("worker fixture failed (handled %v, logger %v)", ok, closeErr)
					}
					for _, rec := range readCLIRecords(t, &wire) {
						if err := streams.Log.Handle(ctx, rec); err != nil {
							return 2, err
						}
					}
					return controllerInternalStatus(streams.Err, e), nil
				}
				call := func(ctx context.Context, req controller.Request, cio controller.ClientIO) error {
					a, b := net.Pipe()
					done := make(chan struct{})
					go func() { defer close(done); server.ServeConn(ctx, b, controller.Principal{}) }()
					if cio.Log == nil {
						cio.Log = controller.HostLogSink()
					}
					e := controller.Call(ctx, a, hello, req, cio)
					<-done
					return e
				}
				previous := controllerTargetForCommand
				t.Cleanup(func() { controllerTargetForCommand = previous })
				controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
					return controllerTarget{Space: "dev", Operator: !strings.HasPrefix(mode, "host-"), Call: call}, nil
				}
				var out, diag, shown bytes.Buffer
				root := newClientRootCmd()
				args := []string{"box", "attach", "coder"}
				if strings.HasSuffix(mode, "box-use") {
					args = append(args, "--box-use")
				}
				root.SetArgs(args)
				root.SetIn(strings.NewReader(""))
				root.SetOut(&out)
				root.SetErr(&diag)

				restore := bindCLITestLogger(t, &shown)
				e := executeRoot(root, func() (*cobra.Command, error) { return root.ExecuteContextC(t.Context()) })
				restore()
				output := diag.String() + shown.String()
				t.Logf("exit=%d err=%v stderr=%q logs=%q", classifyError(e), e, diag.String(), shown.String())
				if classifyError(e) != status || strings.Count(output, fmt.Sprintf("The session of coder exited with status %d at", status)) != 1 || strings.Contains(output, "handshake: EOF") || strings.Contains(output, "Error: session exited") {
					t.Fail()
				}
			})
		}
	}
}

func TestStartupExitReview2AbsentRecordedStatus(t *testing.T) {
	for _, field := range []string{"", "exit_code: null\n", "exit_code: 0\n"} {
		t.Run(fmt.Sprintf("field_%q", field), func(t *testing.T) {
			c := startupExitEngine(t, "", field+"exited_at: 2026-12-01T12:04:31Z\nlaunch_token: "+startupToken+"\n")
			var shown bytes.Buffer
			restore := bindCLITestLogger(t, &shown)
			err := waitForAttachSocket(t.Context(), c, "coder", startupToken)
			result, handled := startupExitResult(err)
			restore()
			t.Logf("handled=%v result=%v diagnostic=%q", handled, result, shown.String())
			if hasStatus := field == "exit_code: 0\n"; handled != hasStatus || (!hasStatus && (err == nil || classifyError(err) != exitRuntime)) {
				t.Fail()
			}
		})
	}
}

func TestStartupExitReview2DetachedWorkloadFailure(t *testing.T) {
	engine := startupExitEngine(t, "", tombstoneRecord("23", startupToken))
	previous := startWorkloadSession
	t.Cleanup(func() { startWorkloadSession = previous })
	startWorkloadSession = func(ctx context.Context, c *container.Client, space, name string, w io.Writer, noUpdate bool, updated *bool, opts sessionStartOptions) (string, error) {
		return "", waitForAttachSocket(ctx, c, name, startupToken)
	}
	err := startRestartedWorkload(t.Context(), engine, "dev", "coder", io.Discard)
	t.Logf("detached workload restart: exit=%d, err=%v", classifyError(err), err)
	if classifyError(err) != exitRuntime || strings.Contains(err.Error(), "before the attach connected") || !strings.Contains(err.Error(), "recover with yoloctl box attach") {
		t.Fail()
	}
}
