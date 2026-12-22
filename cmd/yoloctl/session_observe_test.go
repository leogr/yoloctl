package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/features"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/modelcatalog"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

// observeFixture fakes the container bind, the generation preparation and
// the reader on top of the identity fixture.
type observeFixture struct {
	*identityFixture
	bound    bool
	boundErr error
	prepared []string // "gen/previousGone"
	prepErr  error
	reports  map[uint64][]observe.Observation
	// agyModels is the account's captured model list, nil before login.
	agyModels modelcatalog.AgyCatalog
}

func newObserveFixture(t *testing.T) *observeFixture {
	f := &observeFixture{identityFixture: newIdentityFixture(t), bound: true, reports: map[uint64][]observe.Observation{},
		agyModels: modelcatalog.AgyCatalog{{ID: "gemini-3-8-flash-high", Label: agyModelLabel}}}
	saved := []any{observationBoundFn, prepareObservationFn, readObservationFn, observationOwnerFn}
	t.Cleanup(func() {
		observationBoundFn = saved[0].(func(context.Context, *container.Client, *agentbox.Config) (bool, error))
		prepareObservationFn = saved[1].(func(string, uint64, int, int, bool) (bool, error))
		readObservationFn = saved[2].(func(context.Context, string, uint64, observe.Cursor, int, time.Time) (observe.Result, error))
		observationOwnerFn = saved[3].(func() (int, int, bool))
	})
	observationBoundFn = func(context.Context, *container.Client, *agentbox.Config) (bool, error) { return f.bound, f.boundErr }
	prepareObservationFn = func(_ string, gen uint64, _, _ int, previousGone bool) (bool, error) {
		f.prepared = append(f.prepared, strconv.FormatUint(gen, 10)+"/"+boolText(previousGone))
		return false, f.prepErr
	}
	readObservationFn = func(_ context.Context, _ string, gen uint64, cur observe.Cursor, _ int, readAt time.Time) (observe.Result, error) {
		res := observe.Result{Cursor: cur, Health: observe.HealthNoReport}
		for _, o := range f.reports[gen] {
			if o.Offset > cur.Offset {
				o.Generation, o.ReadAt = gen, readAt
				res.Observations = append(res.Observations, o)
				res.Cursor.Offset, res.Health = o.Offset, observe.HealthOK
			}
		}
		res.Cursor.Generation = gen
		return res, nil
	}
	observationOwnerFn = func() (int, int, bool) { return 1000, 1000, true }
	// Each test is one command: its live-read budget starts fresh.
	viewReads.Lock()
	viewReads.start = time.Time{}
	viewReads.Unlock()
	return f
}

func boolText(b bool) string {
	if b {
		return "gone"
	}
	return "unproven"
}

func TestDetachedRestartReportsOnlyItsSettledGenerationUnderQuiet(t *testing.T) {
	f := newObserveFixture(t)
	cfg := claudeBox()
	prior, err := f.launchOnce(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.exit(cfg.Name, 0)
	f.noteExit(cfg)
	generation := prior.Launch.Generation + 1
	f.reports[generation] = []observe.Observation{
		{Offset: 10, Event: "SessionStart", Source: "startup", SessionID: prior.Assigned.ID, AgentTS: sessionNow()},
		{Offset: 20, Event: "SessionStart", Source: "clear", SessionID: "7c9e6679-7425-40de-944b-e07fc1f90ae7", AgentTS: sessionNow()},
	}
	reader := readObservationFn
	reads := 0
	readObservationFn = func(ctx context.Context, dir string, gen uint64, cur observe.Cursor, uid int, at time.Time) (observe.Result, error) {
		reads++
		if gen != generation {
			t.Errorf("startup sampled generation %d, want %d", gen, generation)
		}
		return reader(ctx, dir, gen, cur, uid, at)
	}
	oldStart := startSessionWithoutAttachFn
	t.Cleanup(func() { startSessionWithoutAttachFn = oldStart })
	startSessionWithoutAttachFn = func(ctx context.Context, c *container.Client, _, name string, _ io.Writer, _, _ bool, _ sessionStartOptions) error {
		l := f.begin(cfg)
		defer l.Release()
		return l.launch(ctx, c, cfg, agentsession.KindResume, f.start(name))
	}
	var shown strings.Builder
	logger := prettylog.New(&shown, prettylog.Options{Format: prettylog.FormatPlain, Verbosity: prettylog.Quiet})
	restore := logging.SetLogger(logger)
	t.Cleanup(func() { _ = logger.Close(); restore() })
	if err := startDetachedAgent(held(t.Context()), cfg, io.Discard, true, false, true, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("Box coder: the agent reported starting conversation %s without confirming a resume.", prior.Assigned.ID)
	if reads != 1 || strings.Count(shown.String(), want) != 1 || strings.Contains(shown.String(), f.reports[generation][1].SessionID) {
		t.Fatalf("reads=%d report=%q, want %s", reads, shown.String(), want)
	}
	rec, _, err := agentsession.Load(cfg.Space, cfg.Name)
	if err != nil || rec.Resume == nil || rec.Resume.Outcome != agentsession.OutcomeUnverified || rec.Current != nil {
		t.Fatalf("report changed the persisted conversation: %+v %v", rec, err)
	}
}

// planObserved runs ensureAgentSession's tracked tail: fold, plan, launch.
func (f *observeFixture) planObserved(cfg *agentbox.Config, opts sessionStartOptions) (*agentsession.Record, error) {
	f.t.Helper()
	l := f.begin(cfg)
	defer l.Release()
	if err := l.observeCurrentLaunch(f.t.Context(), cfg); err != nil {
		return nil, err
	}
	kind, err := l.plan(opts, &f.notices)
	if err != nil {
		return nil, err
	}
	ctx := context.WithValue(f.t.Context(), agyLaunchCatalogKey{}, agyCatalogLookup(func() (modelcatalog.AgyCatalog, string) {
		return f.agyModels, "1.5.3"
	}))
	if err := l.launch(ctx, container.New("work"), cfg, kind, f.start(cfg.Name)); err != nil {
		return nil, err
	}
	rec, _, err := agentsession.Load("work", cfg.Name)
	return rec, err
}

// learningTracking is cfg's tracking under a claude profile without
// assign_args, so its conversation IDs are learned.
func learningTracking(f *observeFixture, cfg *agentbox.Config) *conversationTracking {
	tr := f.tracking(cfg)
	profile := *tr.profile
	spec := *profile.Session
	spec.AssignArgs = nil
	profile.Session = &spec
	tr.profile = &profile
	return tr
}

func (f *identityFixture) beginWith(tr *conversationTracking, cfg *agentbox.Config) *trackedLaunch {
	f.t.Helper()
	l, err := beginTrackedSession(held(f.t.Context()), tr, "work", cfg.Name)
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}

// describeLearner is box session's text for cfg under tr's profile.
func describeLearner(t *testing.T, cfg *agentbox.Config, tr *conversationTracking) string {
	t.Helper()
	var out strings.Builder
	writeBoxSession(&out, &boxSessionView{Box: cfg.Name, Space: "work", Conversation: agentsession.Describe(cfg, tr.profile, false, "")})
	return out.String()
}

func observedBox() *agentbox.Config {
	cfg := claudeBox()
	cfg.Features = []string{"claude", "github", "yolo.agent.observe"}
	return cfg
}

func TestLaunchCarriesTheGenerationOnlyWhenObservable(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	argv := f.starts[0]
	selector := []string{"env", "-u", observe.EnvGeneration, "-u", observe.EnvLaunch, "YOLOCTL_AGENT_GEN=1"}
	if i := slices.Index(argv, "claude"); i < len(selector) || !slices.Equal(argv[i-len(selector):i], selector) {
		t.Fatalf("a bound launch carries its generation: %v", argv)
	}
	if rec.Observed == nil || rec.Observed.Generation != 1 || rec.Observed.Health != string(observe.HealthNoReport) {
		t.Fatalf("a new launch starts observing with no report: %+v", rec.Observed)
	}
	if f.recordAtStart.Observed == nil || f.recordAtStart.Launch.State != agentsession.StateDispatching {
		t.Fatal("the generation is saved with the dispatching write, before the holder starts")
	}

	for name, setup := range map[string]func(*observeFixture){
		"old container":  func(f *observeFixture) { f.bound = false },
		"inspect failed": func(f *observeFixture) { f.boundErr = errors.New("vm down") },
		"root missing":   func(f *observeFixture) { f.prepErr = observe.ErrUnavailable },
	} {
		g := newObserveFixture(t)
		setup(g)
		rec, err := g.planObserved(claudeBox(), sessionStartOptions{})
		if err != nil || len(g.starts) != 1 {
			t.Fatalf("%s: observation must never block a launch: %v", name, err)
		}
		// env -u takes bare names. Only an assignment selects a launch.
		if slices.ContainsFunc(g.starts[0], func(a string) bool {
			return strings.HasPrefix(a, observe.EnvGeneration+"=") || strings.HasPrefix(a, observe.EnvLaunch+"=")
		}) {
			t.Errorf("%s: an unobservable launch got a selector: %v", name, g.starts[0])
		}
		if rec.Observed == nil || (rec.Observed.Health != string(observe.HealthUnsupported) && rec.Observed.Health != string(observe.HealthUnavailable)) {
			t.Errorf("%s: health not recorded: %+v", name, rec.Observed)
		}
	}
	g := newObserveFixture(t)
	g.bound = false
	rec, _ = g.planObserved(claudeBox(), sessionStartOptions{})
	want := "the container predates agent observation; it starts with the box's next yoloctl box recreate coder --space work"
	if rec.Observed.Health != string(observe.HealthUnsupported) || rec.Observed.Detail != want {
		t.Fatalf("an old container names its recreate: %+v", rec.Observed)
	}
}

func TestPiResumeRequiresItsPackagedValidator(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "pi")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	flag := session.PiResumeValidatorFlag(startupToken)
	extension := filepath.Join(dir, "observer.mjs")
	launch := func(resumeID string) (string, error) {
		argv := piRecipeArgv([]string{program, "--session", id}, "", resumeID, flag)
		argv[slices.Index(argv, features.PiRecipeExtension)] = extension
		out, err := exec.CommandContext(t.Context(), argv[0], argv[1:]...).CombinedOutput()
		return string(out), err
	}
	if out, err := launch(id); err == nil || !strings.Contains(out, "missing or unreadable: --"+flag) || strings.Contains(out, "--session") {
		t.Fatalf("missing validator launched managed resume: %q, %v", out, err)
	}
	if out, err := launch(""); err != nil || !strings.Contains(out, id) || strings.Contains(out, "--extension") {
		t.Fatalf("missing optional observer blocked manual Pi: %q, %v", out, err)
	}
	if err := os.WriteFile(extension, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := launch(id); err != nil || !strings.Contains(out, "--"+flag+"\n--session\n"+id) || strings.Contains(out, "--help") {
		t.Fatalf("managed resume did not require the validator at launch: %q, %v", out, err)
	}
	if out, err := launch(""); err != nil || !strings.Contains(out, "--extension") || strings.Contains(out, "--yoloctl-pi-resume") {
		t.Fatalf("manual Pi required the optional observer: %q, %v", out, err)
	}
}

func TestPiResumeStartupExitKeepsScopedRepair(t *testing.T) {
	for _, tc := range []struct {
		name        string
		code        int
		refusal     session.PiResumeRefusal
		wantCommand string
	}{
		{"validator", 1, session.PiResumeValidator, "yoloctl box recreate coder --space work"},
		{"unverified", 1, session.PiResumeUnverified, "yoloctl box restart coder --space work --agent-session=new"},
		{"same status without diagnostic", 1, "", ""},
		{"former status collision", 78, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := startupExitEngine(t, "", "")
			f := newObserveFixture(t)
			prepare := preparePiRecipeFn
			t.Cleanup(func() { preparePiRecipeFn = prepare })
			preparePiRecipeFn = func(string, int, int) error { return nil }
			cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "pi", Account: "main"}
			if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
				t.Fatal(err)
			}
			f.reports[1] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: "0f8fad5b-d9cb-469f-a165-70867728950e", Source: "startup", AgentTS: sessionNow()}}
			f.exit(cfg.Name, 0)
			f.noteExit(cfg)
			l := f.begin(cfg)
			defer l.Release()
			if err := l.observeCurrentLaunch(t.Context(), cfg); err != nil {
				t.Fatal(err)
			}
			kind, err := l.plan(sessionStartOptions{}, &f.notices)
			if err != nil || kind != agentsession.KindResume {
				t.Fatalf("planned %q, %v", kind, err)
			}
			err = l.launch(t.Context(), c, cfg, kind, func(argv []string, token string, _ *session.ModelSelection, _ string) (*controller.ListenerStart, error) {
				record := tombstoneRecord(strconv.Itoa(tc.code), token)
				if tc.refusal != "" {
					record += "pi_resume_refusal: " + string(tc.refusal) + "\n"
				}
				if err := os.WriteFile(os.Getenv("TOMBSTONE_FIXTURE"), []byte(record), 0o600); err != nil {
					t.Fatal(err)
				}
				readVMRecordedExitFn = session.ReadVMRecordedExit
				return nil, waitForAttachSocket(t.Context(), c, cfg.Name, token)
			})
			var out strings.Builder
			t.Cleanup(bindCLITestLogger(t, &out))
			result, handled := startupExitResult(err)
			if !handled || classifyError(result) != tc.code || !strings.Contains(out.String(), "before the attach connected") {
				t.Fatalf("untreated startup exit: %v, %v, %q", result, err, out.String())
			}
			if tc.wantCommand != "" {
				if !strings.Contains(result.Error(), tc.wantCommand) {
					t.Fatalf("startup exit lost the scoped remedy %q: %v", tc.wantCommand, result)
				}
			} else if strings.Contains(result.Error(), "yoloctl box ") {
				t.Fatalf("unrelated exit got a remedy: %v", result)
			}
		})
	}
}

func TestPiTrackedLaunchKeepsItsOwnSavedSessionAndHolderBinding(t *testing.T) {
	f := newObserveFixture(t)
	f.names = []string{"coder", "other"}
	old := preparePiRecipeFn
	t.Cleanup(func() { preparePiRecipeFn = old })
	var bindings []string
	preparePiRecipeFn = func(dir string, _, _ int) error {
		bindings = append(bindings, dir)
		return nil
	}
	first := &agentbox.Config{Name: "coder", Space: "work", Agent: "pi", Account: "main"}
	second := *first
	second.Name = "other"
	for _, cfg := range []*agentbox.Config{first, &second} {
		rec, err := f.planObserved(cfg, sessionStartOptions{})
		if err != nil {
			t.Fatal(err)
		}
		argv := f.starts[len(f.starts)-1]
		if rec.Launch.Kind != agentsession.KindLearn || rec.Target() != "" || slices.Contains(argv, "--session") {
			t.Fatalf("Pi must choose the initial ID: %+v %v", rec, argv)
		}
		dir, err := layout.AgentObserveDir(cfg.Name)
		if err != nil {
			t.Fatal(err)
		}
		if bindings[len(bindings)-1] != dir {
			t.Fatalf("prepared leaf %q, want %q", bindings[len(bindings)-1], dir)
		}
		binding := observe.PiRecipeBinding(rec.Launch.Token)
		dirIndex := slices.Index(argv, "PI_CODING_AGENT_DIR=/home/sandbox/.pi/agent")
		bindingIndex := slices.Index(argv, observe.PiRecipeBindingEnv+"="+binding)
		if genIndex := slices.Index(argv, "YOLOCTL_AGENT_GEN=1"); genIndex <= dirIndex || dirIndex < 0 || bindingIndex <= genIndex || !slices.Contains(argv, "YOLOCTL_PI_RESUME_ID=") || argv[len(argv)-1] != "pi" {
			t.Fatalf("tracked Pi wrapper and prefixes are out of order: %v", argv)
		}
	}
	for _, tt := range []struct {
		box *agentbox.Config
		id  string
	}{
		{first, "0f8fad5b-d9cb-469f-a165-70867728950e"},
		{&second, "7c9e6679-7425-40de-944b-e07fc1f90ae7"},
	} {
		f.reports[1] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: tt.id, Source: "startup", AgentTS: sessionNow()}}
		f.exit(tt.box.Name, 0)
		f.noteExit(tt.box)
		rec, err := f.planObserved(tt.box, sessionStartOptions{})
		if err != nil {
			t.Fatal(err)
		}
		argv := f.starts[len(f.starts)-1]
		if rec.Launch.Kind != agentsession.KindResume || rec.Resume.Requested != tt.id || !slices.Contains(argv, "YOLOCTL_PI_RESUME_ID="+tt.id) || !slices.Equal(argv[len(argv)-3:], []string{"pi", "--session", tt.id}) {
			t.Fatalf("%s resumed the wrong conversation: %+v %v", tt.box.Name, rec.Resume, argv)
		}
		status := agentsession.Describe(tt.box, f.tracking(tt.box).profile, true, "different-token")
		if untrackedPiConversation(status) {
			t.Fatalf("a stale launch permits legacy attachment: %+v", status)
		}
	}
	f.exit(first.Name, 0)
	f.noteExit(first)
	rec, err := f.planObserved(first, sessionStartOptions{Override: "new"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Launch.Kind != agentsession.KindLearn || slices.Contains(f.starts[len(f.starts)-1], "--session") {
		t.Fatalf("explicit new session retained the Pi UUID: %+v", rec)
	}
	f.reports[rec.Launch.Generation] = []observe.Observation{{
		Offset: 10, Event: "SessionStart", SessionID: "192aef42-4add-4de5-bb33-23ae8f5446bf",
		Source: "startup", AgentTS: sessionNow(),
	}}
	f.exit(first.Name, 0)
	f.noteExit(first)
	first.AgentSession = &agentbox.AgentSession{Default: "new"}
	rec, err = f.planObserved(first, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Launch.Kind != agentsession.KindLearn || slices.Contains(f.starts[len(f.starts)-1], "--session") {
		t.Fatalf("never resumed the prior Pi UUID: %+v", rec)
	}
}

func TestPreviousGenerationIsDroppableOnlyAfterAClosedLaunch(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.exit("coder", 0)
	f.noteExit(cfg)
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	// Neither keep nor new can skip settlement of a bound launch.
	delete(f.marker, "coder")
	f.unit["coder"] = false
	for _, mode := range []string{"keep", "new"} {
		if _, err := f.planObserved(cfg, sessionStartOptions{Override: mode}); err == nil {
			t.Fatalf("%s skipped settlement", mode)
		}
	}
	// Strict absence proves the launch ended without establishing an exit.
	l := f.begin(cfg)
	err := settlePreviousLaunch(held(t.Context()), nil, cfg, l.lock, "No session holder or marker remains.")
	l.Release()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.planObserved(cfg, sessionStartOptions{Override: "new"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.prepared, []string{"1/unproven", "2/gone", "3/gone"}) {
		t.Fatalf("previousGone comes only from a closed launch: %v", f.prepared)
	}
}

// D3 (a): a resume the agent answered with another conversation is not
// refused; the next start resumes the conversation it reported and records
// the requested one as switched.
func TestReportedMismatchResumesTheReportedConversation(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assigned := rec.Assigned.ID
	f.exit("coder", 0)
	f.noteExit(cfg)
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	// The resumed launch (generation 2) reports another conversation, then
	// exits; a subagent line naming the requested id changes nothing.
	f.reports[2] = []observe.Observation{
		{Offset: 10, Event: "SessionStart", SessionID: assigned, Source: "resume", Subagent: true, AgentTS: time.Unix(1, 0)},
		{Offset: 20, Event: "SessionStart", SessionID: "7c9e6679-7425-40de-944b-e07fc1f90ae7", Source: "startup", AgentTS: time.Unix(2, 0)},
		{Offset: 30, Event: "Stop", Effort: "high", AgentTS: time.Unix(3, 0)},
	}
	f.exit("coder", 0)
	f.noteExit(cfg)
	const reported = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	rec, err = f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatalf("a folded mismatch must not refuse the next start: %v", err)
	}
	if f.recordAtStart.Assigned.ID != reported || f.recordAtStart.Assigned.Source != agentsession.AssignedSwitched || !slices.Contains(f.starts[2], reported) {
		t.Fatalf("the next start resumes the reported conversation: %+v %v", f.recordAtStart.Assigned, f.starts[2])
	}
	p := rec.Previous[len(rec.Previous)-1]
	if p.ID != assigned || p.Why != agentsession.WhySwitched || p.To != reported || p.Source != "startup" || rec.Resume.Requested != reported {
		t.Fatalf("the requested conversation is kept as switched: %+v %+v", rec.Previous, rec.Resume)
	}
}

// The reporter is required (D1): every Claude box composes it, whatever its
// declared features, so an existing box gets it with its next recreate and no
// create-time default is needed.
func TestEveryClaudeBoxRequiresItsReporter(t *testing.T) {
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	newCmd := func(args ...string) *cobra.Command {
		cmd := &cobra.Command{}
		cmd.Flags().StringSlice("features", nil, "")
		cmd.Flags().StringArray("feature", nil, "")
		cmd.Flags().String("image", "", "")
		if err := cmd.Flags().Parse(args); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	opts := agentboxCreateOptions{}
	applyAgentProfileDefaults(newCmd(), &opts, profile)
	if !slices.Equal(opts.Features, []string{"claude", "github", "yolo.agent.observe"}) {
		t.Fatalf("box create prefills the required features: %v", opts.Features)
	}
	for _, declared := range [][]string{{"claude", "github"}, nil, {"npm"}} {
		cfg := claudeBox()
		cfg.Features = declared
		effective, err := agentbox.EffectiveFeaturesStrict(cfg)
		if err != nil || !slices.Contains(effective, profile.PushFeature()) {
			t.Fatalf("declared %v: effective %v, %v", declared, effective, err)
		}
	}
}

// resumedThenReports runs an assigned launch, an exit and a resume, then
// gives the resumed launch (generation 2) these reports and an exit.
func resumedThenReports(f *observeFixture, cfg *agentbox.Config, reports func(assigned string) []observe.Observation) string {
	f.t.Helper()
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		f.t.Fatal(err)
	}
	assigned := rec.Assigned.ID
	f.exit("coder", 0)
	f.noteExit(cfg)
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		f.t.Fatal(err)
	}
	f.reports[2] = reports(assigned)
	f.exit("coder", 0)
	f.noteExit(cfg)
	return assigned
}

// D3 (a): the next start resumes the last observed conversation, whatever
// the agent switched through, and never refuses a divergence.
func TestTheNextStartResumesTheLastObservedConversation(t *testing.T) {
	const other = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	for name, tc := range map[string]struct {
		reports func(string) []observe.Observation
		// switched: the start adopts other; otherwise it keeps the assigned.
		switched bool
	}{
		"resumed then clear": {func(a string) []observe.Observation {
			return []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: a, Source: "resume"}, {Offset: 20, Event: "SessionStart", SessionID: other, Source: "clear"}}
		}, true},
		"A, B, back to A": {func(a string) []observe.Observation {
			return []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: a, Source: "resume"}, {Offset: 20, Event: "SessionStart", SessionID: other, Source: "clear"},
				{Offset: 30, Event: "SessionStart", SessionID: a, Source: "resume"}}
		}, false},
		"switch, then compact": {func(a string) []observe.Observation {
			return []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: other, Source: "resume"}, {Offset: 20, Event: "SessionStart", SessionID: other, Source: "compact"}}
		}, true},
		"subagent names another": {func(a string) []observe.Observation {
			return []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: a, Source: "resume"}, {Offset: 20, Event: "SessionStart", SessionID: other, Source: "startup", Subagent: true}}
		}, false},
	} {
		f := newObserveFixture(t)
		cfg := observedBox()
		assigned := resumedThenReports(f, cfg, tc.reports)
		rec, err := f.planObserved(cfg, sessionStartOptions{})
		if err != nil {
			t.Errorf("%s: a reported switch must not refuse the next start: %v", name, err)
			continue
		}
		want := assigned
		if tc.switched {
			want = other
		}
		if !slices.Contains(f.starts[2], want) || rec.Assigned.ID != want || rec.Resume.Requested != want || rec.Current.ID != want {
			t.Errorf("%s: the start resumes %s: %v %+v %+v", name, want, f.starts[2], rec.Assigned, rec.Resume)
		}
		if got := len(rec.Previous) > 0 && rec.Previous[0].Why == agentsession.WhySwitched; got != tc.switched {
			t.Errorf("%s: previous %+v", name, rec.Previous)
		}
		if f.notices.Len() != 0 {
			t.Errorf("%s: an ordinary switch prints nothing: %q", name, f.notices.String())
		}
	}
	// An assigned conversation that the agent replaced with /clear, then
	// --agent-session=new: both are retired and a fresh one is chosen.
	f := newObserveFixture(t)
	cfg := observedBox()
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	first := rec.Assigned.ID
	f.reports[1] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: first, Source: "startup"}, {Offset: 20, Event: "SessionStart", SessionID: other, Source: "clear"}}
	f.exit("coder", 0)
	f.noteExit(cfg)
	rec, err = f.planObserved(cfg, sessionStartOptions{Override: "new"})
	if err != nil || rec.Assigned.ID == first || rec.Assigned.ID == other || rec.Current != nil || slices.Contains(f.starts[1], "--resume") {
		t.Fatalf("--agent-session=new starts a fresh conversation: %v %+v %v", err, rec, f.starts)
	}
	if len(rec.Previous) != 2 || rec.Previous[0].ID != first || rec.Previous[1].ID != other || rec.Previous[1].Why != agentsession.WhyNewSession {
		t.Fatalf("--agent-session=new after a switch lists both: %+v", rec.Previous)
	}
}

// A resume that exits nonzero without any main-session report is failed; the
// next start requests the same conversation again, says so once, and never
// starts a new one. --agent-session=new still does.
func TestAFailedResumeIsRetriedNeverReplaced(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assigned := rec.Assigned.ID
	f.exit("coder", 0)
	f.noteExit(cfg)
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.exit("coder", 1)
	f.noteExit(cfg)
	rec, err = f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.starts[2], "--resume") || !slices.Contains(f.starts[2], assigned) || rec.Assigned.ID != assigned || len(rec.Previous) != 0 {
		t.Fatalf("a failed resume is retried with the same conversation: %v %+v", f.starts[2], rec)
	}
	if f.recordAtStart.Resume.Generation != 3 || rec.Resume.Outcome != agentsession.OutcomeUnverified {
		t.Fatalf("the retry is a new request: %+v", rec.Resume)
	}
	want := "warning: session: the previous resume of " + assigned + " failed (agent exited with status 1 at 1970-01-01T00:03:20Z). Retrying. To request a new conversation, run yoloctl box restart coder --space work --agent-session=new. This stops running work in the box and clears its tmpfs contents.\n"
	if f.notices.String() != want {
		t.Fatalf("one retry warning:\n%q\nwant\n%q", f.notices.String(), want)
	}
	// --agent-session=new after a failed resume starts a new conversation.
	f.exit("coder", 1)
	f.noteExit(cfg)
	rec, err = f.planObserved(cfg, sessionStartOptions{Override: "new"})
	if err != nil || rec.Assigned.ID == assigned || rec.Previous[0].ID != assigned {
		t.Fatalf("--agent-session=new replaces a failed conversation: %v %+v", err, rec)
	}
	// A nonzero exit after a reported resume is no failure, and a clean
	// exit without a report is none either.
	for name, tc := range map[string]struct {
		code    int
		reports []observe.Observation
	}{
		"reported then crashed": {1, []observe.Observation{{Offset: 10, Event: "SessionStart", Source: "resume"}}},
		"clean exit, no report": {0, nil},
	} {
		g := newObserveFixture(t)
		mine := resumedThenReports(g, cfg, func(string) []observe.Observation { return nil })
		for _, r := range tc.reports {
			r.SessionID = mine
			g.reports[3] = append(g.reports[3], r)
		}
		if _, err := g.planObserved(cfg, sessionStartOptions{}); err != nil {
			t.Fatal(err)
		}
		g.exit("coder", tc.code)
		g.noteExit(cfg)
		g.notices.Reset()
		if _, err := g.planObserved(cfg, sessionStartOptions{}); err != nil || g.notices.Len() != 0 {
			t.Errorf("%s: %v %q", name, err, g.notices.String())
		}
		if g.recordAtStart.Previous != nil {
			t.Errorf("%s: nothing is replaced: %+v", name, g.recordAtStart.Previous)
		}
	}
	// An unreadable generation decides nothing.
	h := newObserveFixture(t)
	resumedThenReports(h, cfg, func(string) []observe.Observation { return nil })
	if _, err := h.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	h.exit("coder", 1)
	h.noteExit(cfg)
	readObservationFn = func(context.Context, string, uint64, observe.Cursor, int, time.Time) (observe.Result, error) {
		return observe.Result{}, observe.ErrUnavailable
	}
	if _, err := h.planObserved(cfg, sessionStartOptions{}); err != nil || h.notices.Len() != 0 {
		t.Fatalf("an unread generation is not failed: %v %q", err, h.notices.String())
	}
}

func TestAnUnverifiableRootFailsClosedBeforeDispatch(t *testing.T) {
	f := newObserveFixture(t)
	f.prepErr = fmt.Errorf("%w: %w: not the capped tmpfs", observe.ErrUnavailable, observe.ErrRootUnverified)
	cfg := observedBox()
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err == nil || !strings.Contains(err.Error(), "cannot be verified") {
		t.Fatalf("an unverified root must refuse the launch: %v", err)
	}
	rec, _, _ := agentsession.Load("work", "coder")
	if len(f.starts) != 0 || rec.Launch == nil || rec.Launch.State != agentsession.StateAllocated {
		t.Fatalf("no holder may start and nothing is dispatched: starts=%d %+v", len(f.starts), rec.Launch)
	}
	// Once the root verifies, the same allocated launch is used once; no
	// launch is replayed.
	f.prepErr = nil
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil || len(f.starts) != 1 || rec.Launch.Generation != 1 || rec.LastGeneration != 1 {
		t.Fatalf("the allocated launch proceeds once: %v starts=%d %+v", err, len(f.starts), rec.Launch)
	}
	// A generation-level failure is an optional report: the launch proceeds.
	g := newObserveFixture(t)
	g.prepErr = fmt.Errorf("%w: gen-1 was already used by an earlier launch attempt", observe.ErrUnavailable)
	rec, err = g.planObserved(cfg, sessionStartOptions{})
	if err != nil || len(g.starts) != 1 || rec.Observed.Health != string(observe.HealthUnavailable) {
		t.Fatalf("an unavailable report never blocks the launch: %v %+v", err, rec.Observed)
	}
}

// describe is box show's conversation view of the fixture box.
func describe(t *testing.T, cfg *agentbox.Config, f *observeFixture) *agentsession.Status {
	t.Helper()
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	m := f.marker[cfg.Name]
	return agentsession.Describe(cfg, profile, f.unit[cfg.Name], m.LaunchToken)
}

func recordBytes(t *testing.T) ([]byte, time.Time) {
	t.Helper()
	path, err := layout.BoxSessionPath("work", "coder")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	info, statErr := os.Stat(path)
	if err != nil || statErr != nil {
		t.Fatal(err, statErr)
	}
	return data, info.ModTime()
}

func TestViewsShowTheLiveLaunchsReportsWithoutWriting(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.reports[1] = []observe.Observation{
		{Offset: 10, Event: "SessionStart", SessionID: rec.Assigned.ID, Source: "startup", Model: "claude-sonnet-5-5", AgentTS: time.Unix(10, 0).UTC()},
		{Offset: 20, Event: "Stop", Effort: "high", AgentTS: time.Unix(20, 0).UTC()},
		{Offset: 25, Event: observe.StatusLine, SessionID: rec.Assigned.ID, Model: "claude-sonnet-5-5", Effort: "high", SelectionRead: true, AgentTS: time.Unix(25, 0).UTC()},
		{Offset: 30, Event: "Stop", Effort: "max", Subagent: true, AgentTS: time.Unix(30, 0).UTC()},
	}
	before, mtime := recordBytes(t)
	st := describe(t, cfg, f)
	o := st.Observed
	if o == nil || o.Live != "current" || o.Model == nil || o.Effort == nil || o.Model.Value != "claude-sonnet-5-5" || o.Effort.Value != "high" || !o.Effort.At.Equal(time.Unix(25, 0)) {
		t.Fatalf("the live holder's complete status line selection is shown: %+v", o)
	}
	if !strings.Contains(strings.Join(st.ReportLines(true), "\n"), "Model: claude-sonnet-5-5 · Effort: high") {
		t.Fatalf("report lines: %q", st.ReportLines(true))
	}
	again := describe(t, cfg, f)
	if again.Observed == nil || again.Observed.Effort == nil || !again.Observed.Effort.At.Equal(o.Effort.At) {
		t.Fatal("a reread is never a new agent event")
	}
	after, mtime2 := recordBytes(t)
	if string(after) != string(before) || !mtime2.Equal(mtime) {
		t.Fatal("a view wrote the record")
	}

	// A divergence or outcome seen only by a view stays pending.
	f.reports[1] = append(f.reports[1], observe.Observation{Offset: 40, Event: "SessionStart", SessionID: "7c9e6679-7425-40de-944b-e07fc1f90ae7", Source: "clear", AgentTS: time.Unix(40, 0)})
	st = describe(t, cfg, f)
	if st.Observed.Diverged == nil || !st.Observed.Diverged.Pending || !strings.Contains(st.Line(), "(clear), not yet folded") ||
		!st.Switched() || st.Current.ID != "7c9e6679-7425-40de-944b-e07fc1f90ae7" {
		t.Fatalf("a view-time divergence is agent-reported and pending: %+v %q", st.Observed.Diverged, st.Line())
	}
	if after, _ := recordBytes(t); string(after) != string(before) {
		t.Fatal("a view persisted a divergence")
	}

	// An unavailable live read is explicit, never absent values.
	readObservationFn = func(context.Context, string, uint64, observe.Cursor, int, time.Time) (observe.Result, error) {
		return observe.Result{}, fmt.Errorf("%w: not mounted", observe.ErrUnavailable)
	}
	st = describe(t, cfg, f)
	if !strings.HasPrefix(st.Observed.Live, "unavailable") || st.Observed.Model != nil || !strings.Contains(st.Line(), "live reports unavailable") {
		t.Fatalf("unavailable live values: %+v %q", st.Observed, st.Line())
	}
}

func TestViewsNeverShowAnotherGenerationsReports(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	f.reports[1] = []observe.Observation{{Offset: 10, Event: "Stop", Effort: "low", AgentTS: time.Unix(1, 0)}}
	f.exit("coder", 0)
	f.noteExit(cfg)
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	if st := describe(t, cfg, f); st.Observed == nil || st.Observed.Generation != 2 || st.Observed.Effort != nil {
		t.Fatalf("launch 2 shows none of launch 1's values: %+v", st.Observed)
	}
}

func TestLiveJoinsFoldOnlyUnderTheSpaceOperation(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.reports[1] = []observe.Observation{{Offset: 10, Event: observe.StatusLine, SessionID: rec.Assigned.ID, Model: "claude-sonnet-5-5", Effort: "medium", SelectionRead: true, AgentTS: time.Unix(1, 0)}}
	before, _ := recordBytes(t)
	foldLiveLaunch(t.Context(), "work", "coder")
	if after, _ := recordBytes(t); string(after) != string(before) {
		t.Fatal("a fast-path attach without the space operation wrote the record")
	}
	foldLiveLaunch(held(t.Context()), "work", "coder")
	rec, _, err = agentsession.Load("work", "coder")
	if err != nil || rec == nil {
		t.Fatalf("read saved conversation: %v", err)
	}
	if !rec.Observed.CompleteSelection() || rec.Observed.Model.Value != "claude-sonnet-5-5" || rec.Observed.Effort.Value != "medium" {
		t.Fatalf("a held live join persists the fold: %+v", rec.Observed)
	}
}

// never retires the finished conversation before the divergence check, so it
// starts fresh after a divergent launch; an uncertain launch still refuses.
func TestNeverStartsFreshAfterADivergentLaunchButRefusesUncertainty(t *testing.T) {
	const other = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	f := newObserveFixture(t)
	cfg := observedBox()
	cfg.AgentSession = &agentbox.AgentSession{Default: agentbox.AgentSessionNew}
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	first := rec.Assigned.ID
	f.reports[1] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: first, Source: "startup"}, {Offset: 20, Event: "SessionStart", SessionID: other, Source: "clear"}}
	f.exit("coder", 0)
	f.noteExit(cfg)
	rec, err = f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatalf("never must start fresh after a divergent launch: %v", err)
	}
	if rec.Assigned.ID == first || rec.Assigned.ID == other || rec.Previous[0].ID != first || rec.Previous[0].Why != agentsession.WhyNewSession || rec.Observed.Diverged != nil {
		t.Fatalf("a fresh conversation, the old one retired by never, no divergence carried: %+v", rec)
	}
	// Launch 2 leaves no holder evidence: uncertain stays refused first.
	delete(f.marker, "coder")
	f.unit["coder"] = false
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err == nil {
		t.Fatal("never must not replace an uncertain launch silently")
	}
}

// The real held ensure entry folds a live launch on its earliest return; a
// fast-path entry without the space operation writes nothing.
func TestHeldEnsureEntryFoldsTheLiveLaunch(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	rec, err := f.planObserved(cfg, sessionStartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f.reports[1] = []observe.Observation{{Offset: 10, Event: observe.StatusLine, SessionID: rec.Assigned.ID, Model: "claude-sonnet-5-5", Effort: "medium", SelectionRead: true, AgentTS: time.Unix(1, 0)}}
	before, _ := recordBytes(t)
	if _, err := ensureAgentSession(t.Context(), container.New("work"), "work", "coder", io.Discard, false, nil, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	if after, _ := recordBytes(t); string(after) != string(before) {
		t.Fatal("an entry without the space operation wrote the record")
	}
	if _, err := ensureAgentSession(held(t.Context()), container.New("work"), "work", "coder", io.Discard, false, nil, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	rec, _, err = agentsession.Load("work", "coder")
	if err != nil || rec == nil {
		t.Fatalf("read saved conversation: %v", err)
	}
	if !rec.Observed.CompleteSelection() || rec.Observed.Model.Value != "claude-sonnet-5-5" || rec.Observed.Effort.Value != "medium" {
		t.Fatalf("the held live join persists the fold: %+v", rec.Observed)
	}
}

func TestBoxSessionTextShowsTheWholeObservation(t *testing.T) {
	var out strings.Builder
	writeBoxSession(&out, &boxSessionView{Box: "coder", Space: "work", Session: boxSessionState{State: boxSessionRunning}, Conversation: statusFixture()})
	text := out.String()
	for _, want := range []string{
		"Observed:     0b8f6e3c-1d2a-4f5b-8c7d-9e0f1a2b3c4d · resume · generation 3 · ok (agent-reported)",
		"Model: claude-opus-5-5 · Effort: high",
		"Source: statusline · Reported at: 2026-10-22T09:00:00Z",
		"version 2.1.311 (statusline at",
		"context 84000 of 200000 tokens, 42% (statusline at",
		"live reports read by this view",
		"the agent switched from the assigned conversation to 5d1c0000-0000-4000-8000-000000000001 (clear), not yet folded",
		"reported mismatch, not yet folded",
		"Conversation: 0b8f6e3c-1d2a-4f5b-8c7d-9e0f1a2b3c4d  assigned 2026-10-22T09:00:00Z (switched)\n",
		"Current:      5d1c0000-0000-4000-8000-000000000001 · last observed clear at 2026-10-22T09:00:00Z\n",
		"Selection:    reported by the agent\n",
		"Previous:     5d1c0000-0000-4000-8000-000000000000  2026-10-22T09:00:00Z  new-session\n",
		"              5d1c0000-0000-4000-8000-000000000002  2026-10-22T09:00:00Z  switched to 0b8f6e3c-1d2a-4f5b-8c7d-9e0f1a2b3c4d (resume)\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("box session text lacks %q:\n%s", want, text)
		}
	}
	st := statusFixture()
	st.Observed.Live = "unavailable: agent observation unavailable: context deadline exceeded"
	out.Reset()
	writeBoxSession(&out, &boxSessionView{Box: "coder", Space: "work", Conversation: st})
	if !strings.Contains(out.String(), "live reports unavailable: agent observation unavailable: context deadline exceeded") {
		t.Fatalf("an unavailable live read is explicit:\n%s", out.String())
	}
	// No switch, an agent that does not report its selection, and one that
	// learns its conversation IDs.
	st = statusFixture()
	st.Current.ID, st.Selection = st.ID, agentsession.SelectionUnknown
	out.Reset()
	writeBoxSession(&out, &boxSessionView{Box: "coder", Space: "work", Conversation: st})
	if strings.Contains(out.String(), "Current:") || !strings.Contains(out.String(), "Selection:    not reported by claude: an in-app switch to an already loaded conversation is not visible to yoloctl\n") {
		t.Fatalf("current only when it differs; the selection limit is explicit:\n%s", out.String())
	}
}

func TestBoxSessionTextNamesALearnedConversation(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	learner := learningTracking(f, cfg)
	if st := describeLearner(t, cfg, learner); !strings.Contains(st, "Conversation: none yet (learned from the agent's first report)\n") {
		t.Fatalf("a learning box without a report:\n%s", st)
	}
	l := f.beginWith(learner, cfg)
	kind, err := l.plan(sessionStartOptions{}, &f.notices)
	if err != nil || kind != agentsession.KindLearn {
		t.Fatalf("a profile without assign args learns: %q %v", kind, err)
	}
	if err := l.launch(t.Context(), container.New("work"), cfg, kind, f.start(cfg.Name)); err != nil {
		t.Fatal(err)
	}
	l.Release()
	if !slices.Equal(f.starts[0], []string{"env", "-u", "YOLOCTL_PROMPT_FILE", "-u", teamSelectorEnv, "ANTHROPIC_CONFIG_DIR=/home/sandbox/.claude/anthropic", "CLAUDE_CONFIG_DIR=/home/sandbox/.claude", "DISABLE_AUTOUPDATER=1", "env", "-u", observe.EnvGeneration, "-u", observe.EnvLaunch, "YOLOCTL_AGENT_GEN=1", "claude", "--dangerously-skip-permissions"}) {
		t.Fatalf("a learn launch is today's argv with the generation: %v", f.starts[0])
	}
	const learned = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	f.reports[1] = []observe.Observation{{Offset: 10, Event: "SessionStart", SessionID: learned, Source: "startup", AgentTS: time.Unix(10, 0).UTC()}}
	if st := describeLearner(t, cfg, learner); !strings.Contains(st, "Conversation: "+learned+"  assigned 1970-01-01T00:00:10Z (learned)\n") {
		t.Fatalf("a view shows the learned conversation:\n%s", st)
	}
	f.exit("coder", 0)
	f.noteExit(cfg)
	l = f.beginWith(learner, cfg)
	defer l.Release()
	if err := l.observeCurrentLaunch(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if kind, err := l.plan(sessionStartOptions{}, &f.notices); err != nil || kind != agentsession.KindResume || l.conversation() != learned {
		t.Fatalf("the next start resumes the learned conversation: %q %v %q", kind, err, l.conversation())
	}
}

func TestCodexRestartsPreservePersonalArgsAfterResume(t *testing.T) {
	f := newObserveFixture(t)
	cfg := &agentbox.Config{
		Name: "coder", Space: "work", Agent: "codex", Account: "main",
		AgentExtraArgs: []string{"--model", "gpt-6.1-sol", "--no-alt-screen"},
	}
	const id = "7c9e6679-7425-40de-944b-e07fc1f90ae7"
	defaults := []string{"--ask-for-approval", "never", "--sandbox", "danger-full-access"}
	launch := func(gen int, opts sessionStartOptions, args []string) *agentsession.Record {
		t.Helper()
		rec, err := f.planObserved(cfg, opts)
		if err != nil {
			t.Fatal(err)
		}
		want := append([]string{"env", "-u", "YOLOCTL_PROMPT_FILE", "-u", teamSelectorEnv, "CODEX_HOME=/home/sandbox/.codex",
			"env", "-u", observe.EnvGeneration, "-u", observe.EnvLaunch, "YOLOCTL_AGENT_GEN=" + strconv.Itoa(gen), "codex"}, args...)
		if got := f.starts[gen-1]; !slices.Equal(got, want) {
			t.Fatalf("launch %d argv = %q, want %q", gen, got, want)
		}
		return rec
	}
	fresh := append(slices.Clone(defaults), cfg.AgentExtraArgs...)
	resume := append([]string{"resume", id}, defaults...)
	resume = append(resume, cfg.AgentExtraArgs...)
	launch(1, sessionStartOptions{}, fresh)
	now := time.Unix(10, 0).UTC()
	f.reports[1] = []observe.Observation{
		{Offset: 10, Event: "SessionStart", SessionID: id, Source: "startup", AgentTS: now},
		{Offset: 20, Event: observe.Query, SessionID: id, Model: "gpt-6.2-astra", Effort: "high", AgentTS: now},
	}
	for gen := 2; gen <= 3; gen++ {
		f.exit(cfg.Name, 0)
		f.noteExit(cfg)
		rec := launch(gen, sessionStartOptions{}, resume)
		if rec.Resume == nil || rec.Resume.Requested != id {
			t.Fatalf("launch %d resume = %+v, want %s", gen, rec.Resume, id)
		}
		// The first resumed launch ends before any fresh report arrives.
		if rec.Observed == nil || rec.Observed.Effort != nil {
			t.Fatalf("launch %d inherited an effort report: %+v", gen, rec.Observed)
		}
	}
	f.exit(cfg.Name, 0)
	f.noteExit(cfg)
	launch(4, sessionStartOptions{Override: "new"}, fresh)
}

func TestUnmanagedCodexKeepsPersonalArguments(t *testing.T) {
	cfg := &agentbox.Config{
		Name: "coder", Space: "work", Agent: "codex", Account: "main",
		AgentExtraArgs: []string{"resume", "7c9e6679-7425-40de-944b-e07fc1f90ae7", "-m", "gpt-6.1-sol"},
	}
	if tracking, _, err := sessionTrackingFor(cfg); err != nil || tracking == nil {
		t.Fatalf("personal arguments changed tracking: %v", err)
	}
	cfg.AgentSession = &agentbox.AgentSession{Default: agentbox.AgentSessionUnmanaged}
	tracking, _, err := sessionTrackingFor(cfg)
	if err != nil || tracking != nil {
		t.Fatalf("unmanaged Codex launch tracked: %v (%v)", tracking, err)
	}
	got, _, err := resolveSessionArgv(t.Context(), cfg)
	want := []string{"env", "-u", "YOLOCTL_PROMPT_FILE", "-u", teamSelectorEnv, "CODEX_HOME=/home/sandbox/.codex",
		"env", "-u", observe.EnvGeneration, "-u", observe.EnvLaunch, "codex", "--ask-for-approval", "never", "--sandbox", "danger-full-access",
		"resume", "7c9e6679-7425-40de-944b-e07fc1f90ae7", "-m", "gpt-6.1-sol"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("manual argv = %q (%v), want %q", got, err, want)
	}
}

// A reader that honours its context ends at the command's deadline with an
// explicit unavailable value, and no reader outlives the call. This shows the
// cooperative budget, not syscall cancellation or a hard wall-clock bound.
func TestASlowLiveReadEndsAtTheCommandDeadline(t *testing.T) {
	f := newObserveFixture(t)
	cfg := observedBox()
	if _, err := f.planObserved(cfg, sessionStartOptions{}); err != nil {
		t.Fatal(err)
	}
	saved := observationViewBudget
	t.Cleanup(func() { observationViewBudget = saved })
	observationViewBudget = 100 * time.Millisecond
	readObservationFn = func(ctx context.Context, _ string, _ uint64, _ observe.Cursor, _ int, _ time.Time) (observe.Result, error) {
		select {
		case <-ctx.Done():
			return observe.Result{}, fmt.Errorf("%w: %w", observe.ErrUnavailable, ctx.Err())
		case <-time.After(10 * time.Second):
			return observe.Result{}, errors.New("the read was never bounded")
		}
	}
	started := time.Now()
	st := describe(t, cfg, f)
	if elapsed := time.Since(started); elapsed > 2*time.Second || !strings.Contains(st.Observed.Live, "deadline exceeded") {
		t.Fatalf("live read not bounded: %v %q", elapsed, st.Observed.Live)
	}
	if st = describe(t, cfg, f); !strings.Contains(st.Observed.Live, "budget is spent") {
		t.Fatalf("later reads of the same command are skipped explicitly: %q", st.Observed.Live)
	}
}

func TestAKnownBadBindFailsClosedButInspectFailureIsOptional(t *testing.T) {
	f := newObserveFixture(t)
	f.boundErr = fmt.Errorf("check: %w", agentbox.ErrObservationBind)
	if _, err := f.planObserved(observedBox(), sessionStartOptions{}); err == nil || !strings.Contains(err.Error(), "nothing was launched") {
		t.Fatalf("a foreign or read-only bind must refuse: %v", err)
	}
	rec, _, _ := agentsession.Load("work", "coder")
	if len(f.starts) != 0 || rec.Launch.State != agentsession.StateAllocated {
		t.Fatalf("nothing dispatched: starts=%d %+v", len(f.starts), rec.Launch)
	}
	g := newObserveFixture(t)
	g.boundErr = errors.New("nerdctl inspect: connection refused")
	if rec, err := g.planObserved(observedBox(), sessionStartOptions{}); err != nil || len(g.starts) != 1 || rec.Observed.Health != string(observe.HealthUnavailable) {
		t.Fatalf("an inspect that cannot run stays an optional report: %v", err)
	}
}
