package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/boxskills"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/session"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// identityFixture fakes the VM evidence a tracked start reads: the holder
// unit, its marker and its tombstone. Records live under a temporary config.
type identityFixture struct {
	t             *testing.T
	launchCtx     context.Context
	unit          map[string]bool
	marker        map[string]session.Marker
	tombstone     map[string]session.Tombstone
	names         []string
	unitErr       map[string]error
	markerErr     map[string]error
	starts        [][]string
	resumeIDs     []string
	recordAtStart *agentsession.Record
	startErr      error
	// notices collects what plan prints on the start's stderr.
	notices strings.Builder
}

func newIdentityFixture(t *testing.T) *identityFixture {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := &identityFixture{t: t, launchCtx: t.Context(), unit: map[string]bool{}, marker: map[string]session.Marker{}, tombstone: map[string]session.Tombstone{}, names: []string{"coder"}, unitErr: map[string]error{}, markerErr: map[string]error{}}
	t.Cleanup(bindCLITestLogger(t, &f.notices))
	oldActive, oldMarker, oldTomb, oldNames, oldNow := holderUnitActiveFn, readVMMarkerFn, readVMTombstoneFn, listBoxNamesFn, sessionNow
	oldExit := readVMRecordedExitFn
	t.Cleanup(func() { readVMRecordedExitFn = oldExit })
	readVMRecordedExitFn = func(_ context.Context, _ *container.Client, name string) (session.Tombstone, bool) {
		ts, ok := f.tombstone[name]
		return ts, ok
	}
	oldState, oldProbe := holderUnitStateFn, probeVMMarkerFn
	oldResumeFile := resumeFilePresentFn
	// Existing lifecycle fixtures model a saved conversation. Dedicated missing
	// file tests override this seam; real no-follow storage is tested separately.
	resumeFilePresentFn = func(context.Context, *agentbox.Config, *agentprofile.SessionSpec, string) (bool, error) {
		return true, nil
	}
	holderUnitStateFn = func(_ context.Context, _ *container.Client, name string) (bool, error) {
		return f.unit[name], f.unitErr[name]
	}
	probeVMMarkerFn = func(_ context.Context, _ *container.Client, name string) (session.Marker, bool, error) {
		if err := f.markerErr[name]; err != nil {
			return session.Marker{}, false, err
		}
		m, ok := f.marker[name]
		return m, ok, nil
	}
	holderUnitActiveFn = func(_ context.Context, _ *container.Client, name string) bool { return f.unit[name] }
	readVMMarkerFn = func(_ context.Context, _ *container.Client, name string) (session.Marker, bool) {
		m, ok := f.marker[name]
		return m, ok
	}
	readVMTombstoneFn = func(_ context.Context, _ *container.Client, name string) (session.Tombstone, bool) {
		ts, ok := f.tombstone[name]
		return ts, ok
	}
	listBoxNamesFn = func(string) ([]string, error) { return f.names, nil }
	clock := time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)
	sessionNow = func() time.Time { clock = clock.Add(time.Second); return clock }
	t.Cleanup(func() {
		holderUnitActiveFn, readVMMarkerFn, readVMTombstoneFn, listBoxNamesFn, sessionNow = oldActive, oldMarker, oldTomb, oldNames, oldNow
		holderUnitStateFn, probeVMMarkerFn = oldState, oldProbe
		resumeFilePresentFn = oldResumeFile
	})
	return f
}

// held is a context carrying the command wrapper's live space-lock witness.
func held(ctx context.Context) context.Context {
	return context.WithValue(ctx, spaceHeldKey{}, func() bool { return true })
}

func claudeBox(args ...string) *agentbox.Config {
	return &agentbox.Config{Name: "coder", Space: "work", Agent: "claude", Account: "main", AgentExtraArgs: args}
}

func (f *identityFixture) tracking(cfg *agentbox.Config) *conversationTracking {
	f.t.Helper()
	tr, _, err := sessionTrackingFor(cfg)
	if err != nil || tr == nil {
		f.t.Fatalf("box is not tracked: %v", err)
	}
	return tr
}

func (f *identityFixture) begin(cfg *agentbox.Config) *trackedLaunch {
	f.t.Helper()
	l, err := beginTrackedSession(held(f.t.Context()), f.tracking(cfg), "work", cfg.Name)
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}

// start is the fake holder launch: it records argv, captures the record as
// StartHolderUnit would find it, and writes this launch's marker.
func (f *identityFixture) start(name string) func([]string, string, *session.ModelSelection, string) (*controller.ListenerStart, error) {
	return func(argv []string, token string, selection *session.ModelSelection, resumeID string) (*controller.ListenerStart, error) {
		f.starts = append(f.starts, argv)
		f.resumeIDs = append(f.resumeIDs, resumeID)
		rec, _, err := agentsession.Load("work", name)
		if err != nil {
			f.t.Fatal(err)
		}
		f.recordAtStart = rec
		if f.startErr != nil {
			return nil, f.startErr
		}
		f.unit[name] = true
		f.marker[name] = session.Marker{StartedAt: time.Unix(100, 0), HolderPID: 7, LaunchToken: token, ModelSelection: selection}
		return nil, nil
	}
}

// launchOnce plans and runs one tracked launch the way ensureAgentSession
// does with the box running and no holder.
func (f *identityFixture) launchOnce(cfg *agentbox.Config, opts sessionStartOptions) (*agentsession.Record, error) {
	f.t.Helper()
	l := f.begin(cfg)
	defer l.Release()
	kind, err := l.plan(opts, &f.notices)
	if err != nil {
		return nil, err
	}
	if kind == "" {
		f.t.Fatal("a tracked claude box planned an untracked launch")
	}
	start := f.start(cfg.Name)
	if err := l.launch(f.launchCtx, container.New("work"), cfg, kind,
		func(argv []string, token string, selection *session.ModelSelection, resumeID string) (*controller.ListenerStart, error) {
			_, err := start(argv, token, selection, resumeID)
			return sessionListenerStart(f.launchCtx, cfg, nil, opts.Override == "new", resumeID), err
		}); err != nil {
		return nil, err
	}
	rec, _, err := agentsession.Load("work", cfg.Name)
	return rec, err
}

// exit models the holder exit with its tombstone, as the holder writes it.
func (f *identityFixture) exit(name string, code int) {
	m := f.marker[name]
	delete(f.marker, name)
	f.unit[name] = false
	f.tombstone[name] = session.Tombstone{ExitCode: code, ExitedAt: time.Unix(200, 0), LaunchToken: m.LaunchToken}
}

func (f *identityFixture) noteExit(cfg *agentbox.Config) {
	f.t.Helper()
	l := f.begin(cfg)
	defer l.Release()
	if ts, ok := f.tombstone[cfg.Name]; ok {
		if err := l.noteExit(ts); err != nil {
			f.t.Fatal(err)
		}
		delete(f.tombstone, cfg.Name)
	}
}

// F1, then an exit and a resume: a new conversation is assigned by ID, the
// dispatching write precedes the holder launch, the holder binds by token,
// and the next start resumes that same conversation.
func TestTrackedLaunchAssignsThenResumes(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox("--model", "opus")
	cfg.Features = append(cfg.Features, "yolo.chat.skill")
	rec, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := rec.Assigned.ID
	if f.recordAtStart == nil || f.recordAtStart.Launch.State != agentsession.StateDispatching || f.recordAtStart.Assigned.ID != id {
		t.Fatalf("holder launched before dispatching was saved: %+v", f.recordAtStart)
	}
	argv := f.starts[0]
	if !slices.Contains(argv, "--session-id") || !slices.Contains(argv, id) || slices.Contains(argv, "--resume") || argv[len(argv)-1] != "opus" {
		t.Fatalf("assign argv = %v", argv)
	}
	if !strings.Contains(strings.Join(argv, " "), "CLAUDE_CONFIG_DIR=") {
		t.Fatalf("launch env prefix lost: %v", argv)
	}
	if !slices.Contains(argv, "ANTHROPIC_CONFIG_DIR=/home/sandbox/.claude/anthropic") {
		t.Fatal("initial launch lost native profile relocation", argv)
	}
	if !slices.Contains(argv, aircDeliveryWakeEnv+"=mentions") {
		t.Fatal("initial launch lost the worker wake default", argv)
	}
	if rec.Launch.State != agentsession.StateLaunched || rec.Launch.Holder != "7@1970-01-01T00:01:40Z" {
		t.Fatalf("launch not bound to its holder: %+v", rec.Launch)
	}
	f.exit("coder", 0)
	f.noteExit(cfg)
	cfg.Role = "coordinator"
	rec, err = f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	argv = f.starts[1]
	if !slices.Contains(argv, "ANTHROPIC_CONFIG_DIR=/home/sandbox/.claude/anthropic") {
		t.Fatal("resumed launch lost native profile relocation", argv)
	}
	if !slices.Contains(argv, aircDeliveryWakeEnv+"=messages") {
		t.Fatal("resumed launch lost the new role's wake default", argv)
	}
	if i := slices.Index(argv, "--resume"); i < 0 || argv[i+1] != id || slices.Contains(argv, "--session-id") {
		t.Fatalf("resume argv = %v", argv)
	}
	if !slices.Equal(f.resumeIDs, []string{"", id}) {
		t.Fatalf("holder received resume IDs %q, want only the tracked resume's ID", f.resumeIDs)
	}
	if rec.Assigned.ID != id || rec.Launch.Generation != 2 || rec.Resume == nil || rec.Resume.Outcome != agentsession.OutcomeUnverified {
		t.Fatalf("resume record = %+v %+v", rec.Launch, rec.Resume)
	}
}

// F2: a launch allocated but never dispatched (crash before the dispatching
// write) launches once with the same reservation.
func TestAllocatedLaunchIsReusedOnce(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		t.Run(fmt.Sprintf("new-session=%t", fresh), func(t *testing.T) {
			f := newIdentityFixture(t)
			cfg := claudeBox()
			l := f.begin(cfg)
			if _, err := l.plan(sessionStartOptions{}, io.Discard); err != nil {
				t.Fatal(err)
			}
			if err := l.rec.Allocate(agentsession.KindAssign, sessionNow()); err != nil {
				t.Fatal(err)
			}
			if err := l.save(); err != nil {
				t.Fatal(err)
			}
			reserved := *l.rec.Launch
			id := l.rec.Assigned.ID
			l.Release()
			rec, err := f.launchOnce(cfg, testLaunchOptions(fresh))
			if err != nil {
				t.Fatal(err)
			}
			if rec.Launch.Generation != reserved.Generation || rec.Launch.Token != reserved.Token || rec.Assigned.ID != id || len(f.starts) != 1 {
				t.Fatalf("allocated reservation not reused once: %+v vs %+v, %d launches", rec.Launch, reserved, len(f.starts))
			}
		})
	}
}

// R1/R2/F4: a dispatched launch with no holder, marker or exit record is
// uncertain whatever the receipts say; a start refuses and names it, and only
// --agent-session=new retires it. Same-token evidence that appears later resolves it.
func TestDispatchedLaunchWithoutEvidenceWaitsForProof(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	f.startErr = errors.New("lost reply")
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err == nil {
		t.Fatal("a lost holder reply succeeded")
	}
	rec, _, _ := agentsession.Load("work", "coder")
	if rec.Launch.State != agentsession.StateDispatching {
		t.Fatalf("lost launch = %+v", rec.Launch)
	}
	f.startErr = nil
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err == nil || !strings.Contains(err.Error(), "previous launch") {
		t.Fatalf("uncertain launch not refused: %v", err)
	}
	if len(f.starts) != 1 {
		t.Fatal("an uncertain launch was replayed")
	}
	again, _, _ := agentsession.Load("work", "coder")
	if again.Launch.Generation != rec.Launch.Generation || again.Launch.State != agentsession.StateDispatching {
		t.Fatalf("refusal changed the record: %+v", again.Launch)
	}
	// A tombstone of that same launch closes it after all.
	l := f.begin(cfg)
	if err := l.noteExit(session.Tombstone{ExitCode: 0, ExitedAt: time.Unix(5, 0), LaunchToken: rec.Launch.Token}); err != nil {
		t.Fatal(err)
	}
	l.Release()
	closed, _, _ := agentsession.Load("work", "coder")
	if closed.Launch.State != agentsession.StateClosed {
		t.Fatalf("same-token exit did not close the uncertain launch: %+v", closed.Launch)
	}
}

func TestTrackedDetachedStartupSettlesWithOrWithoutReporting(t *testing.T) {
	cause := errors.New("holder start reply unavailable")
	for _, report := range []bool{false, true} {
		for _, tc := range []struct {
			name, record string
			dispatched   bool
			startErr     error
			wantState    string
			wantExit     bool
		}{
			{name: "recorded exit", record: "exit_code: 7\nexited_at: 2026-12-01T12:04:31Z\n", dispatched: true, wantState: agentsession.StateClosed, wantExit: true},
			{name: "incomplete record", record: "exit_code: 7\n", dispatched: true, wantState: agentsession.StateDispatching},
			{name: "socket ready without matching evidence", dispatched: true, wantState: agentsession.StateDispatching},
			{name: "lost reply", dispatched: true, startErr: cause, wantState: agentsession.StateDispatching},
			{name: "pre-dispatch failure", startErr: cause, wantState: agentsession.StateClosed},
			{name: "explicit refusal", dispatched: true, startErr: &holderRefusalError{cause}, wantState: agentsession.StateClosed},
		} {
			t.Run(fmt.Sprintf("%s/report=%t", tc.name, report), func(t *testing.T) {
				c := startupExitEngine(t, "", "")
				f := newIdentityFixture(t)
				readVMTombstoneFn = session.ReadVMTombstone
				readVMRecordedExitFn = session.ReadVMRecordedExit
				cfg := claudeBox()
				old := startSessionWithoutAttachFn
				t.Cleanup(func() { startSessionWithoutAttachFn = old })
				startSessionWithoutAttachFn = func(ctx context.Context, _ *container.Client, _, _ string, _ io.Writer, _, _ bool, _ sessionStartOptions) error {
					l := f.begin(cfg)
					defer l.Release()
					kind, err := l.plan(sessionStartOptions{}, io.Discard)
					if err != nil {
						return err
					}
					return l.launch(ctx, c, cfg, kind, func(_ []string, token string, _ *session.ModelSelection, _ string) (*controller.ListenerStart, error) {
						detachedStartupFrom(ctx).dispatched = tc.dispatched
						if tc.record != "" {
							record := tc.record + "launch_token: " + token + "\n"
							if err := os.WriteFile(os.Getenv("TOMBSTONE_FIXTURE"), []byte(record), 0o600); err != nil {
								t.Fatal(err)
							}
						}
						return nil, tc.startErr
					})
				}
				err := startDetachedAgent(held(t.Context()), cfg, io.Discard, true, false, report, sessionStartOptions{})
				rec, _, loadErr := agentsession.Load(cfg.Space, cfg.Name)
				if loadErr != nil || rec == nil || rec.Launch == nil || rec.Launch.State != tc.wantState {
					t.Fatalf("launch %v, load error %v, startup error %v", rec, loadErr, err)
				}
				var known *agentSessionStartError
				wantUncertain := tc.wantState == agentsession.StateDispatching
				if workerEffectsUncertain(err) != wantUncertain || errors.As(err, &known) == wantUncertain ||
					tc.startErr != nil && !errors.Is(err, cause) || strings.Contains(err.Error(), "--agent-session=new") {
					t.Fatalf("wrong detached startup outcome: %v", err)
				}
				var exit *startupExitError
				if errors.As(err, &exit) != tc.wantExit ||
					tc.wantExit && (exit.Status != 7 || rec.Launch.ExitCode == nil || *rec.Launch.ExitCode != 7) ||
					!tc.wantExit && rec.Launch.ExitCode != nil {
					t.Fatalf("wrong exit evidence: %v, launch %+v", err, rec.Launch)
				}
			})
		}
	}
}

func TestNewSessionRetiresAfterProvenEnd(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	f.startErr = errors.New("lost reply")
	_, _ = f.launchOnce(cfg, sessionStartOptions{})
	old, _, _ := agentsession.Load("work", "coder")
	l := f.begin(cfg)
	if err := settlePreviousLaunch(held(t.Context()), nil, cfg, l.lock, "ended"); err != nil {
		t.Fatal(err)
	}
	l.Release()
	f.startErr = nil
	rec, err := f.launchOnce(cfg, sessionStartOptions{Override: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Assigned.ID == old.Assigned.ID || len(rec.Previous) != 1 || rec.Previous[0].ID != old.Assigned.ID || rec.Previous[0].Why != agentsession.WhyNewSession {
		t.Fatalf("new session after uncertainty = %+v", rec)
	}
}

// A proven end closes the previous dispatch without inventing success.
func TestFreshSandboxProofResumesOnlyKnownConversations(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	lock, err := agentsession.LockBox("work", "coder")
	if err != nil {
		t.Fatal(err)
	}
	if err := settlePreviousLaunch(held(t.Context()), nil, cfg, lock, "ended"); err != nil {
		t.Fatal(err)
	}
	lock.Release()
	rec, _, _ := agentsession.Load("work", "coder")
	if rec.Launch.State != agentsession.StateClosed {
		t.Fatalf("a launched conversation was not closed by the restart proof: %+v", rec.Launch)
	}
	delete(f.marker, "coder")
	f.unit["coder"] = false
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil || !slices.Contains(f.starts[1], "--resume") {
		t.Fatalf("the restarted box did not resume: %v %v", err, f.starts)
	}

	// The process may not have written a transcript. Let the ordinary
	// transcript probe decide after a positive end.
	g := newIdentityFixture(t)
	g.startErr = errors.New("lost reply")
	_, _ = g.launchOnce(cfg, sessionStartOptions{})
	lock, _ = agentsession.LockBox("work", "coder")
	if err := settlePreviousLaunch(held(t.Context()), nil, cfg, lock, "ended"); err != nil {
		t.Fatal(err)
	}
	lock.Release()
	g.startErr = nil
	resumeFilePresentFn = func(context.Context, *agentbox.Config, *agentprofile.SessionSpec, string) (bool, error) {
		return false, nil
	}
	if _, err := g.launchOnce(cfg, sessionStartOptions{}); err != nil || !slices.Contains(g.starts[1], "--session-id") {
		t.Fatalf("missing transcript: %v %v", g.starts, err)
	}
}

func TestEndWithoutLaunchLeavesTargetEligible(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	first, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.exit("coder", 0)
	l := f.begin(cfg)
	if err := settlePreviousLaunch(held(t.Context()), nil, cfg, l.lock, "ended"); err != nil {
		t.Fatal(err)
	}
	l.Release()
	rec, _, _ := agentsession.Load("work", "coder")
	if rec.Target() != first.Assigned.ID || rec.Launch.State != agentsession.StateClosed || len(rec.Previous) != 0 {
		t.Fatal("teardown retired the target")
	}
	next, err := f.launchOnce(cfg, sessionStartOptions{Override: "new"})
	if err != nil || next.Target() == first.Target() || len(next.Previous) != 1 || next.Previous[0].ID != first.Target() {
		t.Fatalf("fresh reservation: %+v %v", next, err)
	}
}

// R6/F8: another box of the same account and agent that runs, dispatched or
// left uncertain the same conversation stops a resume here; a closed one
// does not.
func TestResumeRefusesAConversationOwnedElsewhere(t *testing.T) {
	f := newIdentityFixture(t)
	f.names = []string{"coder", "other"}
	cfg := claudeBox()
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.exit("coder", 0)
	f.noteExit(cfg)
	mine, _, _ := agentsession.Load("work", "coder")
	for _, tc := range []struct {
		state string
		live  bool
		want  string
	}{
		{agentsession.StateLaunched, true, "is running in box other"},
		{agentsession.StateDispatching, true, "is running in box other"},
		{agentsession.StateDispatching, false, ""},
		{agentsession.StateLaunched, false, ""},
		{agentsession.StateClosed, false, ""},
	} {
		lock, _ := agentsession.LockBox("work", "other")
		other := agentsession.NewRecord(agentsession.Scope{Account: "main", Provider: "claude"})
		other.LastGeneration = 1
		other.Assigned = &agentsession.Assigned{ID: mine.Assigned.ID, At: time.Unix(1, 0)}
		other.Launch = &agentsession.Launch{Generation: 1, Kind: agentsession.KindResume, State: tc.state, Token: strings.Repeat("c", 32), At: time.Unix(1, 0)}
		if err := agentsession.Save(lock, other); err != nil {
			t.Fatal(err)
		}
		lock.Release()
		f.unit["other"] = tc.live
		l := f.begin(cfg)
		err := l.checkOwner(t.Context(), container.New("work"), mine.Assigned.ID)
		l.Release()
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s live=%v: %v", tc.state, tc.live, err)
			}
			continue
		}
		const freshStart = "To request a new conversation for this box, run yoloctl box start coder --space work --agent-session=new --no-attach"
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasSuffix(err.Error(), freshStart) {
			t.Errorf("%s live=%v: err = %v, want %q", tc.state, tc.live, err, tc.want)
		}
	}
	// Another box whose agent last reported this conversation owns it too.
	lock, _ := agentsession.LockBox("work", "other")
	other := agentsession.NewRecord(agentsession.Scope{Account: "main", Provider: "claude"})
	other.LastGeneration = 1
	other.Assigned = &agentsession.Assigned{ID: "7c9e6679-7425-40de-944b-e07fc1f90ae7", At: time.Unix(1, 0)}
	other.Current = &agentsession.Current{ID: mine.Assigned.ID, Source: "resume", At: time.Unix(1, 0), ReadAt: time.Unix(1, 0), Generation: 1}
	other.Launch = &agentsession.Launch{Generation: 1, Kind: agentsession.KindResume, State: agentsession.StateLaunched, Token: strings.Repeat("c", 32), At: time.Unix(1, 0)}
	if err := agentsession.Save(lock, other); err != nil {
		t.Fatal(err)
	}
	lock.Release()
	f.unit["other"] = true
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err == nil || !strings.Contains(err.Error(), "conversation "+mine.Assigned.ID+" is running in box other") {
		t.Fatalf("a conversation another box last reported is refused: %v", err)
	}
	// The resume target, not the assignment, is checked.
	f.unit["other"] = false
	lock, _ = agentsession.LockBox("work", "coder")
	mine, _, _ = agentsession.Load("work", "coder")
	mine.Current = &agentsession.Current{ID: other.Assigned.ID, Source: "clear", At: time.Unix(1, 0), ReadAt: time.Unix(1, 0), Generation: mine.LastGeneration}
	_ = agentsession.Save(lock, mine)
	lock.Release()
	f.unit["other"] = true
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err == nil || !strings.Contains(err.Error(), "conversation "+other.Assigned.ID+" is running in box other") {
		t.Fatalf("the adopted target is checked: %v", err)
	}
	if rec, _, _ := agentsession.Load("work", "coder"); rec.Assigned.ID != mine.Assigned.ID || rec.Launch.State != agentsession.StateClosed {
		t.Fatalf("a refused start changes nothing: %+v", rec)
	}
}

// Policy never starts a new conversation every time and keeps the old IDs.
func TestNeverPolicyReplacesEachConversation(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	cfg.AgentSession = &agentbox.AgentSession{Default: agentbox.AgentSessionNew}
	first, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.exit("coder", 0)
	f.noteExit(cfg)
	second, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if second.Assigned.ID == first.Assigned.ID || slices.Contains(f.starts[1], "--resume") || second.Previous[0].Why != agentsession.WhyNewSession {
		t.Fatalf("never policy resumed: %v %+v", f.starts[1], second)
	}
}

// A mismatch outcome keeps the record and refuses nothing (D3 (a)): without
// a reported conversation the next start requests the same one again, and
// --agent-session=new still replaces it.
func TestMismatchOutcomeKeepsTheRecordAndResumes(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.exit("coder", 0)
	f.noteExit(cfg)
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	lock, _ := agentsession.LockBox("work", "coder")
	rec, _, _ := agentsession.Load("work", "coder")
	rec.Resume.Outcome = agentsession.OutcomeMismatch
	_ = agentsession.Save(lock, rec)
	lock.Release()
	f.exit("coder", 0)
	f.noteExit(cfg)
	again, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil || again.Assigned.ID != rec.Assigned.ID || !slices.Contains(f.starts[2], rec.Assigned.ID) || len(again.Previous) != 0 {
		t.Fatalf("a mismatch outcome must neither refuse nor replace the conversation: %v %+v %v", err, again, f.starts)
	}
	f.exit("coder", 0)
	f.noteExit(cfg)
	fresh, err := f.launchOnce(cfg, sessionStartOptions{Override: "new"})
	if err != nil || fresh.Assigned.ID == rec.Assigned.ID || fresh.Previous[0].Why != agentsession.WhyNewSession {
		t.Fatalf("--agent-session=new replaces it: %v %+v", err, fresh)
	}
}

// The wrapper's space lock is the witness for a tracked start: missing or
// already released, the start is refused before any lock or record.
func TestTrackedStartNeedsTheHeldSpaceLock(t *testing.T) {
	f := newIdentityFixture(t)
	tr := f.tracking(claudeBox())
	if _, err := beginTrackedSession(t.Context(), tr, "work", "coder"); err == nil {
		t.Fatal("tracked start without the space lock")
	}
	released := context.WithValue(t.Context(), spaceHeldKey{}, func() bool { return false })
	if _, err := beginTrackedSession(released, tr, "work", "coder"); err == nil {
		t.Fatal("tracked start after the space lock was released")
	}
	if rec, ok, _ := agentsession.Load("work", "coder"); ok || rec != nil {
		t.Fatal("a refused start wrote a record")
	}
}

// Agentless, manual and unsupported boxes are never tracked and so never
// take a box lock (the chat server path may already hold it).
func TestOnlyDeclaredSessionBoxesAreTracked(t *testing.T) {
	newIdentityFixture(t)
	for name, cfg := range map[string]*agentbox.Config{
		"agentless": {Name: "chat", Space: "work", Agent: "none", Account: "none"},
		"manual":    {Name: "m", Space: "work", Agent: "claude", Account: "main", AgentSession: &agentbox.AgentSession{Default: "unmanaged"}},
	} {
		if tr, _, err := sessionTrackingFor(cfg); err != nil || tr != nil {
			t.Errorf("%s: tracked=%v err=%v", name, tr != nil, err)
		}
	}
	if tr, _, err := sessionTrackingFor(&agentbox.Config{Name: "cx", Space: "work", Agent: "codex", Account: "main"}); err != nil || tr == nil {
		t.Errorf("a default Codex box is tracked: tracked=%v err=%v", tr != nil, err)
	}
	pi := &agentbox.Config{Name: "pi", Space: "work", Agent: "pi", Account: "main"}
	if tr, _, err := sessionTrackingFor(pi); err != nil || tr == nil {
		t.Errorf("a default Pi box is tracked: tracked=%v err=%v", tr != nil, err)
	}
	for _, args := range [][]string{
		{"--session", "a"}, {"--session-id", "a"}, {"--resume"}, {"-r"}, {"--continue"}, {"-c"},
		{"--fork", "a"}, {"--no-session"},
	} {
		pi.AgentExtraArgs = args
		if tr, policy, err := sessionTrackingFor(pi); err != nil || tr == nil || policy.Policy != agentsession.PolicyKeep {
			t.Errorf("Pi %v: tracked=%v policy=%+v err=%v", args, tr != nil, policy, err)
		}
	}
	explicit := claudeBox("--resume", "x")
	explicit.AgentSession = &agentbox.AgentSession{Default: "keep"}
	if tr, _, err := sessionTrackingFor(explicit); err != nil || tr == nil {
		t.Fatalf("explicit keep with --resume = %v", err)
	}
}

// An attach that finds its own holder live settles a launch left
// dispatching; a holder without the token (one that predates tracking)
// mints and changes nothing.
func TestLiveHolderBindsOnlyItsOwnLaunch(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	f.unit["coder"] = true
	f.marker["coder"] = session.Marker{StartedAt: time.Unix(9, 0), HolderPID: 3}
	bindLiveLaunch(held(t.Context()), container.New("work"), "work", "coder")
	if _, ok, _ := agentsession.Load("work", "coder"); ok {
		t.Fatal("a session that predates tracking minted a record")
	}
	lock, _ := agentsession.LockBox("work", "coder")
	rec := agentsession.NewRecord(f.tracking(cfg).scope)
	_ = rec.Allocate(agentsession.KindAssign, sessionNow())
	_ = rec.Dispatch(1, rec.Launch.Token, "req", "inc", sessionNow())
	_ = agentsession.Save(lock, rec)
	lock.Release()
	bindLiveLaunch(held(t.Context()), container.New("work"), "work", "coder")
	if got, _, _ := agentsession.Load("work", "coder"); got.Launch.State != agentsession.StateDispatching {
		t.Fatalf("another holder bound the launch: %+v", got.Launch)
	}
	f.marker["coder"] = session.Marker{StartedAt: time.Unix(9, 0), HolderPID: 3, LaunchToken: rec.Launch.Token}
	bindLiveLaunch(t.Context(), container.New("work"), "work", "coder")
	if got, _, _ := agentsession.Load("work", "coder"); got.Launch.State != agentsession.StateDispatching {
		t.Fatal("bound without the space lock")
	}
	bindLiveLaunch(held(t.Context()), container.New("work"), "work", "coder")
	if got, _, _ := agentsession.Load("work", "coder"); got.Launch.State != agentsession.StateLaunched || got.Launch.Holder != "3@1970-01-01T00:00:09Z" {
		t.Fatalf("own live holder did not bind: %+v", got.Launch)
	}
}

func TestRestartOfferDescribesConversations(t *testing.T) {
	for _, tc := range []struct {
		status *agentsession.Status
		want   string
	}{
		{nil, "the agent session default is unavailable"},
		{&agentsession.Status{Policy: "new", Tracked: true, Note: agentsession.Untracked}, "with --agent-session-default=new, yoloctl requests a new conversation"},
		{&agentsession.Status{Policy: "keep", Tracked: true}, "the session requests a new tracked conversation"},
		{&agentsession.Status{Policy: "keep", Tracked: true, ID: "old",
			Launch: &agentsession.LaunchView{State: agentsession.StateAllocated, Kind: agentsession.KindLearn}}, "the session requests a new tracked conversation"},
		{&agentsession.Status{Tracked: true, ID: "0b8f6e3c-1d2a-4f5b-8c7d-9e0f1a2b3c4d", Policy: "keep (default)"}, "requests conversation 0b8f6e3c-1d2a-4f5b-8c7d-9e0f1a2b3c4d again"},
		{&agentsession.Status{Tracked: true, ID: "0b8f6e3c-1d2a-4f5b-8c7d-9e0f1a2b3c4d", Policy: "keep (default)",
			Current: &agentsession.CurrentView{ID: "7c9e6679-7425-40de-944b-e07fc1f90ae7", Source: "clear"}}, "requests conversation 7c9e6679-7425-40de-944b-e07fc1f90ae7, the one the agent last reported"},
		{&agentsession.Status{Tracked: true, Note: agentsession.Untracked}, "conversation status: " + agentsession.Untracked},
		{&agentsession.Status{Note: "not tracked: manual"}, "conversation status: not tracked: manual"},
	} {
		if got := restartConversationNote(tc.status); !strings.Contains(got, tc.want) || strings.Contains(got, "resumed successfully") {
			t.Errorf("%+v: %q, want %q", tc.status, got, tc.want)
		}
	}
}

// The admin attach fast path joins a live holder without the ensure;
// --agent-session=new must never take it.
func TestNewSessionBypassesTheAttachFastPath(t *testing.T) {
	if !attachFastPathEligible(true, true, "box attach", []string{"coder"}, false, false) {
		t.Fatal("the ordinary admin attach lost its fast path")
	}
	for _, path := range []string{"box attach", "attach"} {
		if attachFastPathEligible(true, true, path, []string{"coder"}, false, true) {
			t.Fatalf("%s --agent-session=new took the fast path", path)
		}
	}
}

// The witness holds exactly while the command wrapper's space lock does: it
// is absent before the wrapper and false once the operation is released.
func TestSpaceOperationWitnessEndsAtRelease(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if spaceOperationHeld(t.Context()) {
		t.Fatal("a bare context claimed the space lock")
	}
	var during, after bool
	root := &cobra.Command{Use: "yoloctl", SilenceUsage: true, SilenceErrors: true}
	box := &cobra.Command{Use: "box"}
	attach := &cobra.Command{Use: "attach", RunE: func(cmd *cobra.Command, _ []string) error {
		during = spaceOperationHeld(cmd.Context())
		if err := releaseSpaceOperation(cmd.Context()); err != nil {
			return err
		}
		after = spaceOperationHeld(cmd.Context())
		return nil
	}}
	attach.Flags().String("space", "work", "")
	attach.Flags().String(sessionFlag, "", "")
	box.AddCommand(attach)
	root.AddCommand(box)
	registerSpaceOperations(root)
	root.SetArgs([]string{"box", "attach", "coder", "--space", "work", "--agent-session=new"})
	if err := root.ExecuteContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !during || after {
		t.Fatalf("witness during=%v after release=%v", during, after)
	}
}

// B1: an undecidable holder or marker probe of another box that recorded the
// same conversation as launched refuses the resume; only a definite absence
// allows it. Nothing launches and the record stays as it was.
func TestOwnershipInventoryRefusesUnknownLiveness(t *testing.T) {
	f := newIdentityFixture(t)
	f.names = []string{"coder", "other"}
	cfg := claudeBox()
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.exit("coder", 0)
	f.noteExit(cfg)
	mine, _, _ := agentsession.Load("work", "coder")
	lock, _ := agentsession.LockBox("work", "other")
	other := agentsession.NewRecord(agentsession.Scope{Account: "main", Provider: "claude"})
	other.LastGeneration = 1
	other.Assigned = &agentsession.Assigned{ID: mine.Assigned.ID, At: time.Unix(1, 0)}
	other.Launch = &agentsession.Launch{Generation: 1, Kind: agentsession.KindResume, State: agentsession.StateLaunched, Token: strings.Repeat("c", 32), At: time.Unix(1, 0)}
	if err := agentsession.Save(lock, other); err != nil {
		t.Fatal(err)
	}
	lock.Release()
	reset := func() {
		f.unitErr, f.markerErr = map[string]error{}, map[string]error{}
		delete(f.marker, "other")
	}
	for _, tc := range []struct {
		name, want string
		set        func()
	}{
		{"unit probe error", "ownership inventory uncertain: box other", func() { f.unitErr["other"] = errors.New("ssh timed out") }},
		{"malformed marker", "ownership inventory uncertain: box other", func() { f.markerErr["other"] = errors.New("session marker of other is unreadable or malformed") }},
		{"marker without a unit", "is running in box other", func() { f.marker["other"] = session.Marker{StartedAt: time.Unix(1, 0), HolderPID: 9} }},
	} {
		reset()
		tc.set()
		launches := len(f.starts)
		_, err := f.launchOnce(cfg, sessionStartOptions{})
		if err == nil || !strings.Contains(err.Error(), tc.want) || len(f.starts) != launches {
			t.Errorf("%s: err = %v, launches %d→%d", tc.name, err, launches, len(f.starts))
		}
		if rec, _, _ := agentsession.Load("work", "coder"); rec.Launch.State != agentsession.StateClosed || rec.Launch.Generation != mine.Launch.Generation {
			t.Errorf("%s: the refusal changed the record: %+v", tc.name, rec.Launch)
		}
	}
	reset()
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatalf("definite absence elsewhere still refused: %v", err)
	}
}

// B1: --agent-session=new on a running box refuses with the record unchanged while
// the holder or its marker cannot be ruled out.
func TestNewSessionRefusesUnknownLiveness(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.exit("coder", 0)
	f.noteExit(cfg)
	before, _, _ := agentsession.Load("work", "coder")
	reset := func() {
		f.unitErr, f.markerErr, f.unit = map[string]error{}, map[string]error{}, map[string]bool{}
		delete(f.marker, "coder")
	}
	for name, set := range map[string]func(){
		"unit probe error":   func() { f.unitErr["coder"] = errors.New("service manager unavailable") },
		"marker probe error": func() { f.markerErr["coder"] = errors.New("probe failed") },
		"live holder":        func() { f.unit["coder"] = true },
		"leftover marker":    func() { f.marker["coder"] = session.Marker{StartedAt: time.Unix(1, 0), HolderPID: 9} },
	} {
		reset()
		set()
		if running, err := sessionMayRun(t.Context(), container.New("work"), "coder"); err == nil && !running {
			t.Errorf("%s: --agent-session=new allowed", name)
		}
		if rec, _, _ := agentsession.Load("work", "coder"); !reflect.DeepEqual(rec, before) {
			t.Errorf("%s: record changed", name)
		}
	}
	reset()
	if running, err := sessionMayRun(t.Context(), container.New("work"), "coder"); err != nil || running {
		t.Fatalf("definite absence refused: %v", err)
	}
}

// B2: retirement never resets the launch generation, so a later launch never
// takes an earlier conversation's generation (and its observation directory).
func TestGenerationsStayMonotonicAcrossRetirement(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	for i, opts := range []sessionStartOptions{{}, {Override: "new"}, {Override: "new"}, {}} {
		rec, err := f.launchOnce(cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Launch.Generation != uint64(i+1) || rec.LastGeneration != rec.Launch.Generation {
			t.Fatalf("launch %d reused or skipped a generation: %+v (last %d)", i, rec.Launch, rec.LastGeneration)
		}
		f.exit("coder", 0)
		f.noteExit(cfg)
	}
	never := claudeBox()
	never.AgentSession = &agentbox.AgentSession{Default: agentbox.AgentSessionNew}
	rec, err := f.launchOnce(never, sessionStartOptions{})
	if err != nil || rec.Launch.Generation != 5 || len(rec.Previous) != 3 {
		t.Fatalf("never policy restarted the generations: %+v %v", rec, err)
	}
}

// B3: a record that cannot be removed stops destroy before the declaration
// goes, so a later box of the same name never inherits the conversation; a
// repeated destroy finishes, and the next box of that name starts untracked.
func TestDestroyKeepsTheDeclarationWhenTheRecordStays(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	cfg.SchemaVersion = agentbox.SchemaVersion
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	manifest, _ := layout.BoxPath("work", "coder")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte("declared\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := removeSessionRecordFn
	t.Cleanup(func() { removeSessionRecordFn = old })
	removeSessionRecordFn = func(string, string) error { return errors.New("disk busy") }
	if err := removeAgentboxConfig("work", "coder"); err == nil || !strings.Contains(err.Error(), "its declaration is kept. Inspect the cause, then run yoloctl box destroy coder --space work again") {
		t.Fatalf("record removal failure did not stop destroy: %v", err)
	}
	if _, err := os.Stat(manifest); err != nil {
		t.Fatal("the declaration was deleted although the record stayed")
	}
	if _, ok, _ := agentsession.Load("work", "coder"); !ok {
		t.Fatal("the record vanished")
	}
	removeSessionRecordFn = old
	if err := removeAgentboxConfig("work", "coder"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := agentsession.Load("work", "coder"); ok {
		t.Fatal("the repeated destroy left the record")
	}
	// A new box of the same name starts with a new conversation.
	rec, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil || len(rec.Previous) != 0 || rec.Launch.Generation != 1 || !slices.Contains(f.starts[len(f.starts)-1], "--session-id") {
		t.Fatalf("same-name box inherited state: %+v %v", rec, err)
	}
}

// B1 at the attach entry: for a tracked box an undecidable holder unit or
// marker probe refuses before any record change, launch or container work,
// instead of reading as "no session".
func TestTrackedEnsureRefusesUndecidableProbes(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	cfg.SchemaVersion = agentbox.SchemaVersion
	cfg.Image = defaultAgentboxImage
	cfg.Workdir = agentbox.NewEphemeralWorkdir()
	manifest, _ := layout.BoxPath("work", "coder")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	previous := newBoxStateResolver
	t.Cleanup(func() { newBoxStateResolver = previous })
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) {
				return []container.Container{{Name: "coder", Status: "Up"}}, nil
			},
			ProbeSession: func(context.Context, string, string, bool) boxstate.SessionInfo {
				return boxstate.SessionInfo{State: boxstate.SessionNone}
			},
		}
	}
	for name, set := range map[string]func(){
		"unit probe error":   func() { f.unitErr["coder"] = errors.New("service manager unavailable") },
		"marker probe error": func() { f.markerErr["coder"] = errors.New("probe failed") },
	} {
		f.unitErr, f.markerErr = map[string]error{}, map[string]error{}
		set()
		_, err := ensureAgentSession(held(t.Context()), container.New("work"), "work", "coder", io.Discard, true, nil, sessionStartOptions{})
		if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
			t.Errorf("%s: err = %v", name, err)
		}
		if _, ok, _ := agentsession.Load("work", "coder"); ok {
			t.Errorf("%s: a record was written", name)
		}
	}
}

// observeLast records, between launches, the last observation as the
// reporter would: conversation id started at start, and effort and model
// reported by id itself at effortAt (none when empty).
func (f *identityFixture) observeLast(cfg *agentbox.Config, id string, start, effortAt time.Time, effort, model string) {
	f.t.Helper()
	l := f.begin(cfg)
	defer l.Release()
	o := &agentsession.Observed{ID: id, At: start, Generation: l.rec.Launch.Generation}
	if effort != "" {
		o.Effort = &agentsession.ObservedValue{Value: effort, At: effortAt, Session: id, Source: "statusline"}
	}
	if model != "" {
		o.Model = &agentsession.ObservedValue{Value: model, At: effortAt, Session: id, Source: "statusline"}
	}
	l.rec.Observed = o
	if err := l.save(); err != nil {
		f.t.Fatal(err)
	}
}

// Carry a complete selection before the untouched personal suffix.
func TestResumeCarriesTheConversationsLastEffortAndModel(t *testing.T) {
	start := time.Unix(150, 0)
	box := []string{"--effort", "high", "--model", "opus"}
	for _, c := range []struct {
		name, effort, model string
		other               bool
		want                []string // tail after the resume's default args
	}{
		{name: "observed xhigh and fable", effort: "xhigh", model: "claude-fable-5-1", want: slices.Concat([]string{"--effort", "xhigh", "--model", "claude-fable-5-1"}, box)},
		{name: "effort only", effort: "max", want: box},
		{name: "no report", want: box},
		{name: "unlisted effort, option-like model", effort: "ultra", model: "--append-system-prompt=x", want: box},
		{name: "another conversation", effort: "xhigh", model: "claude-fable-5-1", other: true, want: box},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newIdentityFixture(t)
			cfg := claudeBox(box...)
			rec, err := f.launchOnce(cfg, sessionStartOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if first := f.starts[0]; !slices.Equal(first[len(first)-len(box):], box) {
				t.Fatalf("a new conversation changed: %v", first)
			}
			id := rec.Assigned.ID
			f.exit("coder", 0)
			f.noteExit(cfg)
			observed := id
			if c.other {
				observed = "0f3c2a4e-9b1d-4c8e-a7f6-1234567890ab"
			}
			f.observeLast(cfg, observed, start, start.Add(time.Second), c.effort, c.model)
			if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
				t.Fatal(err)
			}
			argv := f.starts[1]
			if i := slices.Index(argv, "--resume"); i < 0 || argv[i+1] != id {
				t.Fatalf("not a resume of %s: %v", id, argv)
			}
			if !slices.Equal(argv[len(argv)-len(c.want):], c.want) || slices.Contains(argv, "--append-system-prompt=x") {
				t.Fatalf("argv %v, want it to end with %v", argv, c.want)
			}
		})
	}
}

// A tracked agent whose box stopped with its holder lost (a
// marker, no holder, no tombstone) records that launch as lost through the
// marker probe and removes the marker before the fresh start; a marker probe
// that fails refuses, removing nothing.
func TestTrackedStoppedBoxRecordsItsLostHolder(t *testing.T) {
	f := newIdentityFixture(t)
	cfg := claudeBox()
	cfg.SchemaVersion = agentbox.SchemaVersion
	cfg.Image = defaultAgentboxImage
	cfg.Workdir = agentbox.NewEphemeralWorkdir()
	manifest, _ := layout.BoxPath("work", "coder")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.launchOnce(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.unit["coder"] = false // the holder is lost; its marker stays
	previousResolver, previousGuard, previousRemove, previousBinary := newBoxStateResolver, guardFreshSessionImageFn, removeVMMarkerFn, ensureVMBinaryFn
	t.Cleanup(func() {
		newBoxStateResolver, guardFreshSessionImageFn, removeVMMarkerFn, ensureVMBinaryFn = previousResolver, previousGuard, previousRemove, previousBinary
	})
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: "work", Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) {
				return []container.Container{{Name: "coder", Status: "Exited (0)"}}, nil
			},
			ProbeSession: func(context.Context, string, string, bool) boxstate.SessionInfo {
				return boxstate.SessionInfo{State: boxstate.SessionLost}
			},
		}
	}
	guardFreshSessionImageFn = func(context.Context, string, string) error { return nil }
	previousPrepare := prepareNativeExistingStart
	t.Cleanup(func() { prepareNativeExistingStart = previousPrepare })
	prepareNativeExistingStart = func(context.Context, *container.Client, *agentbox.Config, bool) (nativePreparedStart, bool, error) {
		return nil, false, nil
	}
	removed := 0
	removeVMMarkerFn = func(context.Context, *container.Client, string) error { removed++; return nil }
	stop := errors.New("stop after the marker handling")
	ensureVMBinaryFn = func(context.Context, *container.Client) error { return stop }

	// A failed marker probe refuses and removes nothing.
	f.markerErr["coder"] = errors.New("probe failed")
	if _, err := ensureAgentSession(held(t.Context()), container.New("work"), "work", "coder", io.Discard, true, nil, sessionStartOptions{}); err == nil || !strings.Contains(err.Error(), "nothing was changed") || removed != 0 {
		t.Fatalf("failed probe: %v removed %d", err, removed)
	}
	f.markerErr = map[string]error{}

	_, err = ensureAgentSession(held(t.Context()), container.New("work"), "work", "coder", io.Discard, true, nil, sessionStartOptions{})
	if !errors.Is(err, stop) || removed != 1 {
		t.Fatalf("err %v removed %d", err, removed)
	}
	rec, _, err := agentsession.Load("work", "coder")
	if err != nil || rec.Launch == nil || rec.Launch.State != agentsession.StateClosed || rec.Launch.ExitCode != nil {
		t.Fatalf("the lost launch was not recorded: %+v %v", rec.Launch, err)
	}
}

func TestTrackedLaunchPiModelOnlyOnFreshConversation(t *testing.T) {
	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	for _, tc := range []struct{ name, model, effort string }{
		{"change", "gateway/one/model-b", "low"}, {"clear", "", ""}, {"unchanged", "one/opus", "high"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newObserveFixture(t)
			old := preparePiRecipeFn
			t.Cleanup(func() { preparePiRecipeFn = old })
			preparePiRecipeFn = func(string, int, int) error { return nil }
			cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "pi", Account: "main", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(), Model: "one/opus", Effort: "high"}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			first, err := f.planObserved(cfg, sessionStartOptions{})
			if err != nil {
				t.Fatal(err)
			}
			marker := f.marker[cfg.Name]
			checkArgs := func(index int, want ...string) {
				t.Helper()
				argv := f.starts[index]
				i := slices.Index(argv, "pi")
				if i < 0 || !slices.Equal(argv[i:], want) || !slices.Contains(argv, observe.PiRecipeBindingEnv+"="+observe.PiRecipeBinding(f.marker[cfg.Name].LaunchToken)) {
					t.Fatalf("holder %d argv %q, want %q", index, argv, want)
				}
			}
			checkArgs(0, "pi", "--provider", "one", "--model", "opus", "--thinking", "high")
			if marker.ModelSelection == nil || *marker.ModelSelection != (session.ModelSelection{Provider: "one", Model: "opus", Effort: "high", Source: "pi argv", Reason: "Model one/opus is not mapped. yoloctl passed it unchanged."}) {
				t.Fatalf("initial marker %+v", marker)
			}
			f.reports[first.Launch.Generation] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: id, Source: "startup", AgentTS: sessionNow(), Model: "reported-c", Effort: "medium"}}
			if tc.name != "unchanged" {
				if changed, err := applySetOptions(cfg, setOptions{Model: &tc.model, Effort: &tc.effort}); err != nil || !changed {
					t.Fatalf("save changed %v: %v", changed, err)
				}
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err = agentbox.Load(cfg.Space, cfg.Name)
			if err != nil || cfg.Model != tc.model || cfg.Effort != tc.effort {
				t.Fatalf("reload: %+v %v", cfg, err)
			}
			if _, err := ensureAgentSession(held(t.Context()), container.New(cfg.Space), cfg.Space, cfg.Name, io.Discard, true, nil, sessionStartOptions{}); err != nil {
				t.Fatal(err)
			}
			if len(f.starts) != 1 || f.marker[cfg.Name] != marker || marker.ModelSelection.Model != "opus" {
				t.Fatal("save or reattach replaced the live holder or its selection")
			}
			f.exit(cfg.Name, 0)
			f.noteExit(cfg)
			resumed, err := f.planObserved(cfg, sessionStartOptions{})
			if err != nil || resumed.Launch.Kind != agentsession.KindResume {
				t.Fatalf("resume %+v: %v", resumed, err)
			}
			checkArgs(1, "pi", "--session", id)
			selection := f.marker[cfg.Name].ModelSelection
			if tc.model == "" && selection != nil || tc.model != "" && (selection == nil || *selection != (session.ModelSelection{Reason: "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation."})) {
				t.Fatalf("resume selection %+v", selection)
			}
			f.exit(cfg.Name, 0)
			f.noteExit(cfg)
			fresh, err := f.planObserved(cfg, sessionStartOptions{Override: "new"})
			if err != nil || fresh.Launch.Kind != agentsession.KindLearn || len(f.starts) != 3 {
				t.Fatalf("fresh %+v: %v", fresh, err)
			}
			switch tc.name {
			case "change":
				checkArgs(2, "pi", "--provider", "gateway", "--model", "one/model-b", "--thinking", "low")
			case "clear":
				checkArgs(2, "pi")
			case "unchanged":
				checkArgs(2, "pi", "--provider", "one", "--model", "opus", "--thinking", "high")
			}
		})
	}
}

// The 680ccdde writer saved these reservations after Allocate(KindResume)
// and before Dispatch. Use the actual locked loader, including after stop.
func TestAllocatedResumeAfterModelSave(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "opencode", "pi", "agy"} {
		for _, stop := range []bool{false, true} {
			for _, fresh := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/stop=%t/fresh=%t", agent, stop, fresh), func(t *testing.T) {
					f := newObserveFixture(t)
					f.bound = false
					cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: agent, Account: "main", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir()}
					if err := cfg.Save(); err != nil {
						t.Fatal(err)
					}
					raw, err := os.ReadFile(filepath.Join("testdata", "allocated-resume-680ccdde", agent+".yaml"))
					if err != nil {
						t.Fatal(err)
					}
					path, err := layout.BoxSessionPath(cfg.Space, cfg.Name)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, raw, 0600); err != nil {
						t.Fatal(err)
					}
					cfg.Model, cfg.Effort = "one/model-b", "high"
					if agent == "agy" {
						cfg.Model = "neon"
					}
					if err := cfg.Save(); err != nil {
						t.Fatal(err)
					}
					cfg, err = agentbox.Load(cfg.Space, cfg.Name)
					if err != nil {
						t.Fatal(err)
					}
					l := f.begin(cfg)
					if l.rec == nil || l.rec.Launch == nil || l.rec.Launch.State != agentsession.StateAllocated || l.rec.Launch.Kind != agentsession.KindResume {
						t.Fatalf("missing reservation: %+v", l.rec)
					}
					reserved, id := *l.rec.Launch, l.rec.Assigned.ID
					if stop {
						if err := settlePreviousLaunch(held(t.Context()), nil, cfg, l.lock, "stopped"); err != nil {
							t.Fatal(err)
						}
					}
					l.Release()
					got, err := f.launchOnce(cfg, testLaunchOptions(fresh))
					if err != nil {
						t.Fatal(err)
					}
					if len(f.starts) != 1 || f.recordAtStart.Launch.State != agentsession.StateDispatching || got.Launch.State != agentsession.StateLaunched || got.Launch.Token != f.recordAtStart.Launch.Token {
						t.Fatalf("dispatch %+v -> %+v", f.recordAtStart, got)
					}
					selection := f.marker[cfg.Name].ModelSelection
					if !fresh {
						const reason = "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation."
						if got.Launch.Generation != reserved.Generation || got.Launch.Token != reserved.Token || got.Target() != id || f.resumeIDs[0] != id || !slices.Contains(f.starts[0], id) || selection == nil || selection.Reason != reason {
							t.Fatalf("retry %+v %+v %q", got, selection, f.starts[0])
						}
						return
					}
					if got.Launch.Generation != reserved.Generation+1 || got.Launch.Token == reserved.Token || got.Target() == id || got.Resume != nil || got.Current != nil || f.resumeIDs[0] != "" || strings.Contains(strings.Join(f.starts[0], " "), id) || len(got.Previous) != 1 || got.Previous[0].ID != id || got.Previous[0].Why != agentsession.WhyNewSession {
						t.Fatalf("pending resume survived: %+v %q", got, f.starts[0])
					}
					if agent == "claude" {
						if got.Launch.Kind != agentsession.KindAssign || got.Assigned == nil || !slices.Contains(f.starts[0], got.Assigned.ID) {
							t.Fatal("missing fresh assignment")
						}
					} else if got.Launch.Kind != agentsession.KindLearn || got.Assigned != nil {
						t.Fatalf("expected learn: %+v", got)
					}
					if agent == "codex" {
						if selection != nil {
							t.Fatalf("Codex uses requirements: %+v", selection)
						}
					} else if selection == nil || selection.Model == "" || selection.Effort != cfg.Effort || !slices.Contains(f.starts[0], selection.Model) && agent != "opencode" {
						t.Fatalf("missing fresh selection: %+v %q", selection, f.starts[0])
					} else if agent == "opencode" && !strings.Contains(openCodeLaunchConfig(t, f.starts[0]), `"model":{"model":"model-b","providerID":"one","variant":"high"}`) {
						t.Fatalf("missing fresh configuration: %q", f.starts[0])
					}
				})
			}
		}
	}
}

func TestAgyCarryBeforePersonalOptions(t *testing.T) {
	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	for _, extra := range [][]string{{"--effort", "low"}, {"--effort=low"}, {"--effort=low", "--model", "native"}, {"--effort"}} {
		for _, complete := range []bool{false, true} {
			t.Run(fmt.Sprintf("%q/complete=%t", extra, complete), func(t *testing.T) {
				f := newObserveFixture(t)
				cfg := agyBox(slices.Concat(extra, []string{"--", "--model", "prompt"})...)
				cfg.Model, cfg.Effort = "neon", "high"
				learnedAgy(t, f, cfg, id)
				if !complete {
					f.reports[1][0].Effort = ""
				}
				if !slices.Equal(f.starts[0][len(f.starts[0])-len(cfg.AgentExtraArgs):], cfg.AgentExtraArgs) {
					t.Fatalf("fresh arguments %q", f.starts[0])
				}
				f.notices.Reset()
				if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
					t.Fatal(err)
				}
				argv := f.starts[1]
				want := cfg.AgentExtraArgs
				expected := session.ModelSelection{Reason: "The saved request is for a new conversation. yoloctl asked the agent to resume the previous conversation."}
				if complete {
					want = slices.Concat([]string{"--model", agyModelLabel}, want)
					expected.Model, expected.Source = agyModelLabel, "resume"
				}
				if len(argv) < len(want) || !slices.Equal(argv[len(argv)-len(want):], want) || slices.Contains(argv, agyModelLabel) != complete {
					t.Fatalf("argv %q want tail %q", argv, want)
				}
				r := buildInspectModelResolution(boxstate.Box{Config: cfg, Session: boxstate.SessionInfo{ModelSelection: f.marker[cfg.Name].ModelSelection}})
				if r == nil || r.Launch == nil || *r.Launch != expected || strings.Contains(f.notices.String(), "overrides") {
					t.Fatalf("launch %+v, notices %s", r, &f.notices)
				}
			})
		}
	}
}

func TestPiTrackedCommandPosition(t *testing.T) {
	check := piArgumentRecorder(t)
	old := preparePiRecipeFn
	t.Cleanup(func() { preparePiRecipeFn = old })
	preparePiRecipeFn = func(string, int, int) error { return nil }
	for _, mode := range []string{agentbox.ModeSolo, agentbox.ModeTeam} {
		for _, bound := range []bool{false, true} {
			for _, requested := range []bool{false, true} {
				for _, verb := range []string{"auth", "mcp", "config", "install", "remove", "uninstall", "update", "list", "split", "assigned", "after assignment", "after delimiter", "prompt operand"} {
					t.Run(fmt.Sprintf("%s/bound=%t/request=%t/%s", mode, bound, requested, verb), func(t *testing.T) {
						f := newObserveFixture(t)
						f.bound = bound
						cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "pi", Account: "main", AgentExtraArgs: []string{verb}}
						if mode == agentbox.ModeTeam {
							cfg.Features = []string{boxskills.TeamFeature}
						}
						if requested {
							cfg.Model, cfg.Effort = "one/model-a", "high"
						}
						assigned := verb == "assigned" || verb == "after assignment"

						if assigned || verb == "split" {
							p, err := agentprofile.Lookup("pi")
							if err != nil {
								t.Fatal(err)
							}
							p.Name = "copy-pi"
							cfg.Agent = p.Name
							if assigned {
								p.Session.AssignArgs = []string{"--session-id", "{{session_id}}"}
								cfg.AgentExtraArgs = []string{"auth", "help"}
								if verb == "assigned" {
									p.DefaultArgs, cfg.AgentExtraArgs = cfg.AgentExtraArgs, nil
								}
							} else {
								p.DefaultArgs = []string{"--agent-dir"}
								cfg.AgentExtraArgs = []string{"custom path", "auth"}
							}
							if err := p.Save(); err != nil {
								t.Fatal(err)
							}
						}
						switch verb {
						case "after delimiter":
							cfg.AgentExtraArgs = []string{"--", "auth"}
						case "prompt operand":
							cfg.AgentExtraArgs = []string{"--system-prompt", "auth"}
						}
						l := f.begin(cfg)
						defer l.Release()
						l.team = agentbox.PromptLaunch{File: boxskills.PromptFile(cfg.Name), Version: agentbox.PromptTextVersion(mode)}
						kind, err := l.plan(sessionStartOptions{}, &f.notices)
						if err != nil {
							t.Fatal(err)
						}
						if err := l.launch(t.Context(), container.New(cfg.Space), cfg, kind, f.start(cfg.Name)); err != nil {
							t.Fatal(err)
						}
						var want []string
						selection := f.marker[cfg.Name].ModelSelection
						if bound {
							want = append(want, "--extension", features.PiRecipeExtension)
						}
						if requested {
							if selection == nil || selection.Model != "model-a" {
								t.Fatalf("missing model %+v", selection)
							}
							want = append(want, "--provider", "one", "--model", "model-a", "--thinking", "high")
						}
						want = append(want, l.profile.DefaultArgs...)
						want = append(want, "-e", boxskills.PromptDir(cfg.Name)+"/pi.mjs")
						if assigned {
							want = append(want, "--session-id", l.rec.Assigned.ID)
						}
						check(t, f.starts[0], append(want, cfg.AgentExtraArgs...))
					})
				}
			}
		}
	}
}

func testLaunchOptions(fresh bool) sessionStartOptions {
	if fresh {
		return sessionStartOptions{Override: "new"}
	}
	return sessionStartOptions{}
}

func TestCarryAfterModelSwitch(t *testing.T) {
	f := newObserveFixture(t)
	cfg := claudeBox()
	first, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	id := first.Assigned.ID
	f.reports[1] = []observe.Observation{
		{Offset: 10, Event: observe.StatusLine, SessionID: id, SelectionRead: true, Model: "opus", Effort: "high", AgentTS: sessionNow()},
		{Offset: 20, Event: "PostModelSwitch", SessionID: id, Model: "sonnet", AgentTS: sessionNow()},
	}
	f.exit(cfg.Name, 0)
	f.noteExit(cfg)
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	argv := f.starts[1]
	if i := slices.Index(argv, "--resume"); i < 0 || i+1 >= len(argv) || argv[i+1] != id || slices.Contains(argv, "--model") || slices.Contains(argv, "--effort") {
		t.Fatalf("resume after model switch: %q", argv)
	}
}

// Someone may sign in to agy after the box was created: agy then reports its
// model, but yoloctl has no list of the account's models yet.
func TestAgyResumeCarriesTheReportedPairWithoutAModelList(t *testing.T) {
	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	for _, tc := range []struct {
		label, effort string
		carried       bool
	}{
		{label: "Gemini Carbon (Medium)", effort: "medium", carried: true},
		{label: "Gemini Carbon (High)", effort: "medium"},
		{label: "Gemini Carbon", effort: "medium"},
	} {
		t.Run(tc.label+"/"+tc.effort, func(t *testing.T) {
			f := newObserveFixture(t)
			f.agyModels = nil
			cfg := agyBox()
			cfg.Model, cfg.Effort = "neon", "high"
			learnedAgy(t, f, cfg, id)
			f.reports[1][0].Model, f.reports[1][0].Effort = tc.label, tc.effort
			if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
				t.Fatal(err)
			}
			argv := f.starts[1]
			i := slices.Index(argv, "--model")
			if !slices.Contains(argv, id) || (i >= 0) != tc.carried || tc.carried && (i+1 >= len(argv) || argv[i+1] != tc.label) {
				t.Fatalf("resume argv %q, want the reported label carried: %t", argv, tc.carried)
			}
		})
	}
}
