package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
)

func TestStartupExitReviewWorkerReportsEarlyExitOnce(t *testing.T) {
	for _, code := range []int{0, 23} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			engine := startupExitEngine(t, "", tombstoneRecord(fmt.Sprint(code), startupToken))
			raw := waitForAttachSocket(t.Context(), engine, "coder", startupToken)
			wire, log := captureCLIRecords(t)
			result, handled := startupExitResult(raw)
			if !handled {
				t.Fatal(raw)
			}
			result = finishMissingBoxWorker(log, result)
			if err := log.Close(); err != nil {
				t.Fatal(err)
			}
			records := readCLIRecords(t, wire)
			hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "dev", Generation: "gen"}
			server := controller.Server{Hello: hello, Operations: controllerOperations, Receipts: controller.Receipts{Dir: t.TempDir()}}
			server.Execute = func(ctx context.Context, _ controller.Principal, _ controller.Request, streams controller.Streams) (int, error) {
				for _, record := range records {
					if err := streams.Log.Handle(ctx, record); err != nil {
						return 2, err
					}
				}
				return controllerInternalStatus(streams.Err, result), nil
			}
			client, peer := net.Pipe()
			done := make(chan struct{})
			go func() { defer close(done); server.ServeConn(t.Context(), peer, controller.Principal{}) }()
			var diagnostic bytes.Buffer
			err := controller.Call(t.Context(), client, hello, controller.Request{ID: "review-fast-attach", Method: "box.attach", Space: "dev", Args: []string{"coder"}}, controller.ClientIO{Err: &diagnostic, Out: io.Discard})
			<-done
			status := classifyError(err)
			want := fmt.Sprintf("The session of coder exited with status %d at 2026-12-01T12:04:31Z before the attach connected.", code)
			all := diagnostic.String()
			if status != code || !strings.Contains(all, want) || strings.Count(all, "exited with status") != 1 {
				t.Fatalf("exit %d, output %q", status, all)
			}
		})
	}
}

func TestStartupExitReviewNoAttachWorkloadKeepsItsOwnFailure(t *testing.T) {
	old := startWorkloadSession
	t.Cleanup(func() { startWorkloadSession = old })
	startWorkloadSession = func(ctx context.Context, c *container.Client, _, name string, _ io.Writer, _ bool, _ *bool, _ sessionStartOptions) (string, error) {
		return "", waitForAttachSocket(ctx, c, name, startupToken)
	}
	for name, recordedToken := range map[string]string{
		"current": startupToken,
		"earlier": "ffffffffffffffffffffffffffffffff",
	} {
		t.Run(name, func(t *testing.T) {
			engine := startupExitEngine(t, "", tombstoneRecord("23", recordedToken))
			err := startRestartedWorkload(t.Context(), engine, "work", "coder", io.Discard)
			if err == nil || !strings.Contains(err.Error(), "managed workload did not start again") ||
				strings.Contains(err.Error(), "before the attach connected") || classifyError(err) != exitRuntime {
				t.Fatalf("no-attach restart returned %d, %v", classifyError(err), err)
			}
		})
	}
}

func TestStartupExitReviewAttachNeedsRecordedStatusAndTime(t *testing.T) {
	for name, fields := range map[string]string{
		"missing_status": "exited_at: 2026-12-01T12:04:31Z\n",
		"missing_time":   "exit_code: 23\n",
	} {
		t.Run(name, func(t *testing.T) {
			engine := startupExitEngine(t, "", fields+"launch_token: "+startupToken+"\n")
			raw := waitForAttachSocket(t.Context(), engine, "coder", startupToken)
			var shown bytes.Buffer
			defer bindCLITestLogger(t, &shown)()
			result, handled := startupExitResult(raw)
			if handled || classifyError(raw) != exitRuntime || !strings.Contains(raw.Error(), "exited during startup") {
				t.Fatalf("incomplete record handled=%v attach status=%d output=%q", handled, classifyError(result), shown.String())
			}
		})
	}
}
