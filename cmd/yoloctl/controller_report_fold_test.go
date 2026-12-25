package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spacelock"
)

// passBox declares a box and launches its agent, as a start leaves it.
func passBox(t *testing.T, f *observeFixture, name, agent string) (*agentbox.Config, *agentsession.Record) {
	t.Helper()
	cfg := &agentbox.Config{Name: name, Space: "work", Agent: agent, Account: "main", ID: agentbox.NewIdentity(),
		Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir()}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.names, name) {
		f.names = append(f.names, name)
	}
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return cfg, rec
}

func sessionRecord(t *testing.T, name string) (*agentsession.Record, string) {
	t.Helper()
	path, err := layout.BoxSessionPath("work", name)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok, err := agentsession.Load("work", name)
	if err != nil || !ok {
		t.Fatalf("record of %s: %v %v", name, ok, err)
	}
	return rec, string(raw)
}

func statusReport(offset int64, model string) observe.Observation {
	return observe.Observation{Offset: offset, Event: observe.StatusLine, Model: model, Effort: "high", SelectionRead: true, AgentTS: time.Unix(offset, 0).UTC()}
}

func foldedModel(rec *agentsession.Record) string {
	if rec.Observed == nil || rec.Observed.Model == nil {
		return ""
	}
	return rec.Observed.Model.Value
}

// The reporter keeps two files. While its box works for hours, the pass moves
// the saved position along, so no file with unread reports is removed.
func TestTheReportPassKeepsThePositionOfABusyBox(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pass   bool
		health observe.Health
	}{{"with the pass", true, observe.HealthOK}, {"without it", false, observe.HealthGap}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newObserveFixture(t)
			_, rec := passBox(t, f, "coder", "claude")
			files, read := map[uint64][]observe.Observation{}, 0
			readObservationFn = func(_ context.Context, _ string, gen uint64, cur observe.Cursor, _ int, at time.Time) (observe.Result, error) {
				res := observe.Result{Cursor: cur, Health: observe.HealthOK, Whole: true}
				if _, kept := files[cur.K]; !kept {
					res.Health = observe.HealthGap
				}
				for k := cur.K; k < 4; k++ {
					for _, o := range files[k] {
						if k > cur.K || o.Offset > cur.Offset {
							o.Generation, o.K, o.ReadAt = gen, k, at
							res.Observations = append(res.Observations, o)
							res.Cursor = observe.Cursor{Generation: gen, K: k, Offset: o.Offset}
						}
					}
				}
				read += len(res.Observations)
				return res, nil
			}
			for k := range uint64(4) {
				report := statusReport(10, []string{"one", "two", "three", "four"}[k])
				report.SessionID, report.AgentTS = rec.Assigned.ID, time.Unix(int64(100+k), 0).UTC()
				files[k] = []observe.Observation{report}
				if k >= 2 {
					delete(files, k-2)
				}
				if tc.pass || k == 0 {
					if err := foldSpaceReports(t.Context(), "work"); err != nil {
						t.Fatal(err)
					}
				}
			}
			foldLiveLaunch(held(t.Context()), "work", "coder")
			got, _ := sessionRecord(t, "coder")
			if got.Observed.Health != string(tc.health) || foldedModel(got) != "four" || tc.pass && read != 4 {
				t.Fatalf("health %s model %s after %d reports, want %s", got.Observed.Health, foldedModel(got), read, tc.health)
			}
		})
	}
}

// A start gets the box lock first, while the pass still knows the old launch.
func TestTheReportPassLeavesANewerLaunchAlone(t *testing.T) {
	f := newObserveFixture(t)
	cfg, first := passBox(t, f, "coder", "claude")
	gen := first.Launch.Generation
	f.reports[gen] = []observe.Observation{statusReport(10, "old")}
	f.reports[gen+1] = []observe.Observation{statusReport(10, "new")}
	lockBox, started, after := lockSessionBoxFn, false, ""
	t.Cleanup(func() { lockSessionBoxFn = lockBox })
	lockSessionBoxFn = func(space, name string) (*agentsession.BoxLock, error) {
		if !started {
			started = true
			f.exit(cfg.Name, 0)
			f.noteExit(cfg)
			if rec, err := f.planObserved(cfg, sessionStartOptions{}); err != nil || rec.Launch.Generation != gen+1 {
				t.Fatalf("second start: %+v %v", rec, err)
			}
			_, after = sessionRecord(t, "coder")
		}
		return lockBox(space, name)
	}
	if err := foldSpaceReports(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	if _, now := sessionRecord(t, "coder"); !started || now != after {
		t.Fatalf("the pass changed the new launch's record:\n%s\nwant\n%s", now, after)
	}
}

func TestTheReportPassSkipsABoxWhileTheSpaceIsBusy(t *testing.T) {
	f := newObserveFixture(t)
	_, rec := passBox(t, f, "coder", "claude")
	f.reports[rec.Launch.Generation] = []observe.Observation{statusReport(10, "new")}
	_, before := sessionRecord(t, "coder")
	unlock, err := spacelock.Acquire(t.Context(), "work", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := foldSpaceReports(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	if _, after := sessionRecord(t, "coder"); after != before {
		t.Fatal("the pass wrote a record while an operation held the space")
	}
	unlock()
	if err := foldSpaceReports(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	if got, _ := sessionRecord(t, "coder"); foldedModel(got) != "new" {
		t.Fatalf("the next pass: %+v", got.Observed)
	}
}

func TestBoxStopDoesNotWaitForTheReportPass(t *testing.T) {
	f := newObserveFixture(t)
	_, rec := passBox(t, f, "coder", "claude")
	f.reports[rec.Launch.Generation] = []observe.Observation{statusReport(10, "new")}
	read, reading, release, done := readObservationFn, make(chan struct{}), make(chan struct{}), make(chan error, 1)
	readObservationFn = func(ctx context.Context, dir string, gen uint64, cur observe.Cursor, uid int, at time.Time) (observe.Result, error) {
		close(reading)
		<-release
		return read(ctx, dir, gen, cur, uid, at)
	}
	go func() { done <- foldSpaceReports(t.Context(), "work") }()
	<-reading
	config, w := os.Getenv("XDG_CONFIG_HOME"), &besideWrapper{}
	box := &fakeBox{reads: []boxRead{{besideT, true}, {besideT, false}}}
	took, err := w.run(t, false, func(ctx context.Context, space string) (func(), error) {
		t.Setenv("XDG_CONFIG_HOME", config) // the wrapper's fixture made its own
		return spacelock.TryAcquire(ctx, space, true)
	}, box)
	if err != nil || took > 2*time.Second || w.ranStop || !slices.Equal(box.stops, []string{besideT}) {
		t.Fatalf("stop: %v after %v, own stop %v, stops %v", err, took, w.ranStop, box.stops)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got, _ := sessionRecord(t, "coder"); foldedModel(got) != "new" {
		t.Fatalf("the pass beside the stop: %+v", got.Observed)
	}
}

// Another background worker has the controller's one place when the pass is due.
func TestTheReportPassRunsSoonAfterThePlaceIsFree(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, begun := &controller.Server{}, time.Now()
		var runs []time.Duration
		stop := scheduleReportFold(t.Context(), server, func(context.Context) error { runs = append(runs, time.Since(begun)); return nil }, logging.L())
		defer stop()
		time.Sleep(4 * time.Minute)
		if ran, err := server.RunMaintenance(t.Context(), func(context.Context) error { time.Sleep(3 * time.Minute); return nil }); !ran || err != nil {
			t.Fatalf("the other worker: %v %v", ran, err)
		}
		time.Sleep(reportFoldPause + time.Second)
		if len(runs) != 1 || runs[0] < 7*time.Minute || runs[0] > 7*time.Minute+reportFoldPause {
			t.Fatalf("passes at %v", runs)
		}
		time.Sleep(reportFoldInterval)
		if len(runs) != 2 || runs[1]-runs[0] != reportFoldInterval {
			t.Fatalf("passes at %v", runs)
		}
	})
}

// An operation cuts the pass after its first box.
func TestACutReportPassComesBackForTheOtherBoxes(t *testing.T) {
	f := newObserveFixture(t)
	for _, name := range []string{"coder", "other"} {
		passBox(t, f, name, "claude")
	}
	f.reports[1] = []observe.Observation{statusReport(10, "new")}
	read, cut := readObservationFn, func() {}
	readObservationFn = func(ctx context.Context, dir string, gen uint64, cur observe.Cursor, uid int, at time.Time) (observe.Result, error) {
		defer func() { cut() }()
		return read(ctx, dir, gen, cur, uid, at)
	}
	folded := func() (names []string) {
		for _, name := range []string{"coder", "other"} {
			if rec, _ := sessionRecord(t, name); foldedModel(rec) == "new" {
				names = append(names, name)
			}
		}
		return names
	}
	synctest.Test(t, func(t *testing.T) {
		passes := 0
		stop := scheduleReportFold(t.Context(), &controller.Server{}, func(ctx context.Context) error {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			if passes++; passes == 1 {
				cut = cancel
			} else {
				cut = func() {}
			}
			return foldSpaceReports(ctx, "work")
		}, logging.L())
		defer stop()
		time.Sleep(reportFoldInterval + time.Second)
		if got := folded(); passes != 1 || !slices.Equal(got, []string{"coder"}) {
			t.Fatalf("cut pass: %d passes, folded %v", passes, got)
		}
		time.Sleep(reportFoldPause)
		if got := folded(); passes != 2 || !slices.Equal(got, []string{"coder", "other"}) {
			t.Fatalf("next pass: %d passes, folded %v", passes, got)
		}
	})
}

// The record decides alone: no engine is asked, and a launch whose container
// is gone gets what its next start would fold.
func TestTheReportPassAsksTheEngineNothing(t *testing.T) {
	f := newObserveFixture(t)
	bin := t.TempDir()
	asked := filepath.Join(bin, "asked")
	for _, name := range []string{"nerdctl", "limactl", "sudo"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho \"$0 $*\" >> "+asked+"\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	boxes := map[string]*agentsession.Record{}
	for _, name := range []string{"coder", "gone"} {
		cfg, rec := passBox(t, f, name, "claude")
		f.reports[rec.Launch.Generation] = []observe.Observation{statusReport(10, "new")}
		profile, err := agentprofile.Lookup(cfg.Agent)
		if err != nil {
			t.Fatal(err)
		}
		now := sessionNow()
		clock := sessionNow
		sessionNow = func() time.Time { return now }
		t.Cleanup(func() { sessionNow = clock })
		if !foldSessionObservation(t.Context(), cfg, rec, profile) {
			t.Fatal("a start has nothing to fold")
		}
		boxes[name] = rec
	}
	delete(f.marker, "gone")
	f.unit["gone"] = false
	if err := foldSpaceReports(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	for name, start := range boxes {
		got, _ := sessionRecord(t, name)
		if foldedModel(got) != "new" || got.Launch.State != agentsession.StateLaunched || foldedModel(start) != "new" ||
			!slices.Equal(got.Observed.Cursor, start.Observed.Cursor) || got.Observed.Health != start.Observed.Health {
			t.Fatalf("%s: %+v, a start folds %+v", name, got.Observed, start.Observed)
		}
	}
	if raw, err := os.ReadFile(asked); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the pass asked the engine: %s %v", raw, err)
	}
}

func TestADrainEndsTheReportPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &controller.Server{Receipts: controller.Receipts{Dir: t.TempDir()}}
		passes, ended := 0, false
		stop := scheduleReportFold(t.Context(), server, func(ctx context.Context) error {
			passes++
			<-ctx.Done()
			time.Sleep(time.Second) // the box whose record it is writing
			ended = true
			return ctx.Err()
		}, logging.L())
		defer stop()
		time.Sleep(reportFoldInterval + time.Second)
		if err := server.Drain(t.Context()); err != nil {
			t.Fatal(err)
		}
		if passes != 1 || !ended {
			t.Fatalf("the drain ended before the pass: %d passes, ended %v", passes, ended)
		}
		time.Sleep(3 * reportFoldInterval)
		if passes != 1 {
			t.Fatalf("a drained controller started a pass: %d", passes)
		}
	})
}

// Agy's effort needs the list in the container; the next join asks for it.
func TestTheReportPassLeavesAgysListToTheNextJoin(t *testing.T) {
	f := newObserveFixture(t)
	cfg, rec := passBox(t, f, "coder", "agy")
	report := statusReport(10, agyModelLabel)
	report.Effort, report.EffortKind = "", observe.EffortDefault
	f.reports[rec.Launch.Generation] = []observe.Observation{report}
	lock, err := agentsession.LockBox(cfg.Space, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	err = agentsession.PublishLastLaunch(lock, cfg, rec.Launch.Token, string(agentsession.PolicyKeep), rec.Launch.Generation, sessionNow(),
		session.RunIdentity{ContainerID: strings.Repeat("a", 64), PID: 50, StartedAt: "2026-12-21T12:00:00Z"})
	lock.Release()
	if err != nil {
		t.Fatal(err)
	}
	catalog, asked := agentsession.ReadSelectionCatalog, 0
	t.Cleanup(func() { agentsession.ReadSelectionCatalog = catalog })
	agentsession.ReadSelectionCatalog = func(context.Context, *agentbox.Config, *agentprofile.Profile) agentsession.SelectionCatalog {
		asked++
		return agentsession.SelectionCatalog{}
	}
	if err := foldSpaceReports(t.Context(), "work"); err != nil {
		t.Fatal(err)
	}
	if got, _ := sessionRecord(t, "coder"); asked != 0 || foldedModel(got) != agyModelLabel {
		t.Fatalf("the pass asked %d times: %+v", asked, got.Observed)
	}
	foldLiveLaunch(held(t.Context()), "work", "coder")
	if asked != 1 {
		t.Fatalf("the join asked %d times", asked)
	}
}
