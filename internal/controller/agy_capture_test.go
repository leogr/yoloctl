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
