package controller

import (
	"context"
	"fmt"
	"io"
	"testing"

	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

func TestAgyCatalogCaptureWaitsForInstallerRelease(t *testing.T) {
	state, err := modelcatalog.OpenAgyState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := modelcatalog.AgyInstall{Box: "caster", Declaration: "selected", Container: "runtime", Account: "owner", Version: "1.5.25"}
	var queued modelcatalog.AgyInstall
	var queuedRun container.Run
	run := container.Run{ID: target.Container, StartedAt: "2026-12-11T00:00:00Z", PID: 421}
	server := &Server{
		Hello: hello(), Receipts: Receipts{t.TempDir()},
		Operations: map[string]Operation{"box.start": {Mutates: true}},
		Agy:        state,
		CaptureAgy: func(installed modelcatalog.AgyInstall, observed container.Run) {
			queued, queuedRun = installed, observed
		},
	}
	server.Execute = func(ctx context.Context, _ Principal, _ Request, streams Streams) (int, error) {
		reply, err := streams.Image(ctx, ImageRequest{Action: "agy-install", Agy: &target, AgyRun: &run})
		if err != nil {
			return 2, err
		}
		if queued != (modelcatalog.AgyInstall{}) {
			return 2, fmt.Errorf("capture released before maintenance: %+v", queued)
		}
		if installed, _ := state.Selection(target); reply.Agy == nil || installed != *reply.Agy || installed.Version != target.Version {
			return 2, fmt.Errorf("verified installation unavailable before release: %+v", installed)
		}
		if err := streams.Release(); err != nil {
			return 2, err
		}
		if queued != *reply.Agy || queuedRun != run {
			return 2, fmt.Errorf("capture = %+v after release, want %+v", queued, *reply.Agy)
		}
		return 0, nil
	}
	if err := invoke(t, server, request("box.start"), nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
}

// A sign-in after the installation leaves the account without a list. The view
// that reads the agent's first conversation report asks for it; nothing waits.
func TestAgyReportAsksForTheMissingCatalog(t *testing.T) {
	state, err := modelcatalog.OpenAgyState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := modelcatalog.AgyInstall{Box: "caster", Declaration: "selected", Container: "runtime", Account: "owner", Version: "1.5.25"}
	run := container.Run{ID: target.Container, StartedAt: "2026-12-11T00:00:00Z", PID: 421}
	other := container.Run{ID: "replaced", StartedAt: run.StartedAt, PID: 421}
	var queued []modelcatalog.AgyInstall
	server := &Server{
		Hello: hello(), Receipts: Receipts{t.TempDir()},
		Operations: map[string]Operation{"box.show": {}, "agent.update": {Mutates: true}},
		Agy:        state,
		CaptureAgy: func(install modelcatalog.AgyInstall, observed container.Run) {
			if observed != run {
				t.Errorf("capture for %+v", observed)
			}
			queued = append(queued, install)
		},
	}
	call := func(method string, req ImageRequest) ImageReply {
		t.Helper()
		var reply ImageReply
		server.Execute = func(ctx context.Context, _ Principal, _ Request, streams Streams) (int, error) {
			var err error
			if reply, err = streams.Image(ctx, req); err != nil {
				return 2, err
			}
			return 0, nil
		}
		if err := invoke(t, server, request(method), nil, io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	// The update lists in the same run, but nobody has signed in yet.
	installed := *call("agent.update", ImageRequest{Action: "agy-install", Agy: &target, AgyRun: &run}).Agy
	if len(queued) != 1 {
		t.Fatalf("the update queued %+v", queued)
	}
	for _, tc := range []struct {
		name   string
		run    *container.Run
		listed bool
		want   int
	}{
		{"no conversation report", nil, false, 0},
		{"another run", &other, false, 0},
		{"a conversation report", &run, false, 1},
		{"the next view", &run, false, 0},
		{"the list is there", &run, true, 0},
	} {
		if tc.listed {
			if ok, err := state.Publish(installed, "native account", modelcatalog.AgyCatalog{{ID: "gemini-5-neon"}}); err != nil || !ok {
				t.Fatal(ok, err)
			}
		}
		queued = nil
		call("box.show", ImageRequest{Action: "agy-selection", Agy: &target, AgyRun: tc.run})
		if len(queued) != tc.want || tc.want == 1 && queued[0] != installed {
			t.Errorf("%s: queued %+v, want %d", tc.name, queued, tc.want)
		}
	}
}
