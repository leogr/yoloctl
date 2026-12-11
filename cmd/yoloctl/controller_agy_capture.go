package main

import (
	"bytes"
	"context"
	"io"
	"sync"
	"time"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/nativerelease"
)

type agyCapture struct {
	run     container.Run
	install modelcatalog.AgyInstall
}

func startControllerAgyCapture(parent context.Context, server *controller.Server, meta string) func() {
	state, err := modelcatalog.OpenAgyState(meta)
	if err != nil {
		logging.L().Warn("agy model selections could not be restored; launches use the shipped catalog", "err", err)
		return func() {}
	}
	server.Agy = state
	ctx, cancel := context.WithCancel(parent)
	var mu sync.Mutex
	pending := map[string]agyCapture{}
	wake := make(chan struct{}, 1)
	server.CaptureAgy = func(target modelcatalog.AgyInstall, run container.Run) {
		mu.Lock()
		pending[target.Box] = agyCapture{run: run, install: target}
		mu.Unlock()

		select {
		case wake <- struct{}{}:
		default:
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-wake:
				mu.Lock()
				batch := pending
				pending = map[string]agyCapture{}
				mu.Unlock()
				for _, request := range batch {
					if ctx.Err() != nil {
						return
					}
					captureAgyModels(ctx, server.Hello.Space, state, request)
				}
			}
		}
	}()
	return func() { cancel(); <-done }
}

var runAgyListing = runNativeBoxExec

func captureAgyModels(parent context.Context, space string, state *modelcatalog.AgyState, request agyCapture) {
	// This detached listing has no client deadline. Bound just this wait.
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	defer cancel()
	target := request.install
	if current, _ := state.Selection(target); current != target {
		return
	}
	cfg, err := agentbox.Load(space, target.Box)
	if err != nil || !target.MatchesDeclaration(cfg.ID) || cfg.Account != target.Account {
		return
	}
	c := container.New(space)
	details, err := c.Inspect(ctx, target.Box)
	if err != nil || !details.Running || !container.SameRun(request.run, container.RunOf(details)) ||
		details.Labels[agentbox.LabelAccount] != target.Account {
		return
	}
	var out bytes.Buffer
	argv := []string{"env", "AGY_CLI_DISABLE_AUTO_UPDATE=true", nativerelease.AgyBinary, "--output-format", "json", "models"}
	// The sandbox controls stdout. A table larger than the private
	// controller frame cannot be used by a launch worker.
	output := &boundedChatWriter{Out: &out, Remaining: controller.MaxFrame}
	if err := runAgyListing(ctx, target.Box, argv, nil, output, io.Discard); err != nil {
		return
	}
	catalog, err := modelcatalog.NormalizeAgy(out.Bytes())
	if err != nil {
		return
	}
	details, err = c.Inspect(ctx, target.Box)
	if err != nil || !details.Running || !container.SameRun(request.run, container.RunOf(details)) || ctx.Err() != nil {
		return
	}
	route := "native account"
	if acct, err := account.Load(space, target.Account); err == nil && acct.Secrets["GEMINI_API_KEY"] != "" {
		route = "Gemini API key configured"
	}
	if _, err := state.Publish(target, route, catalog); err != nil {
		logging.L().Warn("agy model catalog could not be saved", "box", target.Box, "err", err)
	}
}
