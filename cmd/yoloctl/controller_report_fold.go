package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/catalogsnapshot"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacelock"
)

// The report pass. A reporter keeps only its newest files, and the saved
// reading position moves only when a launch's reports are applied under the
// box lock. A box that works for hours without a start, stop or join would
// lose the file that holds the position. So the controller applies every
// launched session's new reports on a schedule, also when nobody looks.
//
// It is maintenance: a drain waits for it, so the last fold of a space stop
// finds the space lock free, and every admitted mutation cancels it. The
// controller runs one maintenance at a time and none beside an operation, so a
// pass that was refused or canceled is due again after the short pause. It
// reads the same lines again.
const (
	reportFoldInterval = 5 * time.Minute
	reportFoldPause    = 5 * time.Second
)

func startControllerReportFold(parent context.Context, server *controller.Server) func() {
	return scheduleReportFold(parent, server, runReportFoldProcess, logging.L())
}

func scheduleReportFold(parent context.Context, server *controller.Server, run func(context.Context) error, log *slog.Logger) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		wait := reportFoldInterval
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			ran, err := server.RunMaintenance(ctx, run)
			wait = reportFoldInterval
			if !ran || errors.Is(err, context.Canceled) {
				wait = reportFoldPause
			} else if err != nil && ctx.Err() == nil {
				log.Warn("Agent report pass deferred", "actor", logging.Controller, "err", err)
			}
		}
	}()
	return func() { cancel(); <-done }
}

func runReportFoldProcess(ctx context.Context) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, executable, "controller-internal", "fold-reports")
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C.UTF-8",
		spaceenv.ContextEnv + "=" + spaceenv.ContextPath}
	cmd.Stderr = os.Stderr
	return waitStorageGCProcess(ctx, cmd)
}

// foldControllerReports is the short-lived worker, with its own copy of the
// catalogs: a custom profile's fold rule can change while the controller runs.
func foldControllerReports(ctx context.Context) error {
	c := spaceenv.Current()
	catalogs, _, cleanup, err := controller.CatalogSnapshot(c.CatalogDir, spaceenv.RunRoot)
	if err != nil {
		return err
	}
	defer cleanup()
	catalogsnapshot.Use(catalogs)
	return foldSpaceReports(ctx, c.Space)
}

// foldSpaceReports takes the space lock for each box anew, so a waiting
// command gets in between two boxes. A busy lock leaves the box to the
// operation that holds it, or to the next pass.
func foldSpaceReports(ctx context.Context, space string) error {
	names, err := agentbox.ListNames(space)
	if err != nil {
		return err
	}
	for _, name := range names {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		unlock, err := spacelock.TryAcquire(ctx, space, true)
		if errors.Is(err, spacelock.ErrBusy) {
			continue
		}
		if err != nil {
			return err
		}
		foldLaunchReports(context.WithValue(ctx, spaceHeldKey{}, func() bool { return true }), space, name, foldPass)
		unlock()
	}
	return nil
}
