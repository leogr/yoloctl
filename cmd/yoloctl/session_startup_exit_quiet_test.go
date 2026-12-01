package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

func TestStartupExitReviewQuiet(t *testing.T) {
	for _, flags := range []string{"", "--quiet", "--log-level error"} {
		mode := "box-use"
		for _, status := range []int{0, 23} {
			t.Run(fmt.Sprintf("%s/%q/%d", mode, flags, status), func(t *testing.T) {
				t.Setenv("XDG_CONFIG_HOME", t.TempDir())
				engine := startupExitEngine(t, "", tombstoneRecord(strconv.Itoa(status), startupToken))
				hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "dev", Generation: "gen"}
				server := controller.Server{Hello: hello, Operations: controllerOperations, Receipts: controller.Receipts{Dir: t.TempDir()}}
				server.Execute = func(ctx context.Context, _ controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
					if req.Method != "box.attach" {
						return 2, fmt.Errorf("unexpected request %s", req.Method)
					}
					var wire bytes.Buffer
					// The worker's level as the request would carry it for these
					// flags (in one test process the root flags do not reach it).
					v := map[string]prettylog.Verbosity{"": prettylog.Normal, "--quiet": prettylog.Quiet, "--log-level error": prettylog.Errors}[flags]
					log := prettylog.New(&wire, prettylog.Options{Format: prettylog.FormatWire, Verbosity: v})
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
				root.SetArgs(append(args, strings.Fields(flags)...))
				root.SetIn(strings.NewReader(""))
				root.SetOut(&out)
				root.SetErr(&diag)

				e := executeRoot(root, func() (*cobra.Command, error) { return root.ExecuteContextC(t.Context()) })
				output := diag.String() + shown.String()
				t.Logf("exit=%d err=%v stderr=%q logs=%q", classifyError(e), e, diag.String(), shown.String())
				if classifyError(e) != status || strings.Contains(output, "handshake: EOF") || strings.Contains(output, "Error: session exited") {
					t.Fail()
				}
			})
		}
	}
}
