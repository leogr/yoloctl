package boxstate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/session"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

func saveBox(t *testing.T, space, name string) *agentbox.Config {
	t.Helper()
	cfg := &agentbox.Config{
		SchemaVersion: agentbox.SchemaVersion,
		Name:          name,
		Space:         space,
		Agent:         "codex",
		Account:       "default",
		Image:         "img",
		Features:      []string{"codex"},
		Workdir: agentbox.Workdir{
			Mode:      agentbox.WorkdirModeHost,
			Source:    "/tmp/repo",
			Canonical: "/tmp/repo",
		},
	}
	if err := cfg.Save(); err != nil {
		t.Fatalf("save box: %v", err)
	}
	return cfg
}

func testResolver(containers []container.Container) Resolver {
	return Resolver{
		ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
			return []vmhost.Instance{{Name: "default", Status: "Running"}}, nil
		},
		ListContainers: func(context.Context, string) ([]container.Container, error) {
			return containers, nil
		},
		ProbeSession: func(_ context.Context, _ string, name string, running bool) SessionInfo {
			if name == "lost" {
				return SessionInfo{State: SessionLost}
			}
			if name == "exited" {
				return SessionInfo{State: SessionExited, ExitCode: 7, ExitedAt: time.Unix(10, 0)}
			}
			if running {
				return SessionInfo{State: SessionRunning}
			}
			return SessionInfo{State: SessionNone}
		},
		InspectActual: func(_ context.Context, cfg *agentbox.Config) (agentbox.ActualState, error) {
			return agentbox.ActualState{
				Exists:        true,
				Image:         cfg.Image,
				ReadOnlyWD:    !cfg.WorkdirWritable(),
				WorkdirSource: cfg.WorkdirSource(),
				WorkdirDest:   cfg.Workdir.ContainerPath(),
				Labels:        map[string]string{agentbox.LabelAgent: cfg.Agent},
				PolicyContent: []byte("policy"),
			}, nil
		},
		ComposePolicy: func(*agentbox.Config) ([]byte, error) {
			return []byte("policy"), nil
		},
		// Mirror the fake InspectActual, which reports actual.Image == cfg.Image:
		// desired == actual on the image axis, so these tests exercise the other
		// drift dimensions without the composed-image resolver in the way.
		ResolvedImage: func(c *agentbox.Config) (string, bool, error) {
			return c.Image, false, nil
		},
	}
}

func TestResolveSpaceUnavailableRuntime(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveBox(t, "default", "coder")
	r := testResolver(nil)
	r.ListSpaces = func(context.Context) ([]vmhost.Instance, error) {
		return []vmhost.Instance{{Name: "default", Status: "Stopped"}}, nil
	}

	boxes, err := r.ResolveSpace(context.Background(), "default", RuntimeSummary)
	if err != nil {
		t.Fatal(err)
	}
	b := boxes[0]
	if b.Runtime != RuntimeUnavailable || b.State != DisplayUnavailable {
		t.Fatalf("unexpected state: %+v", b)
	}
}

func TestResolveSpaceRuntimeStatesAndOrphan(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveBox(t, "default", "coder")
	saveBox(t, "default", "stopped")
	saveBox(t, "default", "lost")
	saveBox(t, "default", "exited")
	containers := []container.Container{
		{Name: "coder", Status: "Up 10 seconds", Image: "img"},
		{Name: "stopped", Status: "Exited (0)", Image: "img"},
		{Name: "lost", Status: "Up 1 minute", Image: "img"},
		{Name: "exited", Status: "Up 1 minute", Image: "img"},
		{Name: "orphan", Status: "Up 1 minute", Image: "img"},
	}

	boxes, err := testResolver(containers).ResolveSpace(context.Background(), "default", RuntimeSummary)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Box{}
	for _, b := range boxes {
		byName[b.Name] = b
	}
	if got := byName["coder"]; got.Runtime != RuntimeRunning || got.Session.State != SessionRunning || got.State != DisplayRunning {
		t.Fatalf("coder state = %+v", got)
	}
	if got := byName["stopped"]; got.Runtime != RuntimeStopped || got.State != DisplayStopped {
		t.Fatalf("stopped state = %+v", got)
	}
	if got := byName["lost"]; got.Session.State != SessionLost || got.State != DisplayLost {
		t.Fatalf("lost state = %+v", got)
	}
	if got := byName["exited"]; got.Session.State != SessionExited || got.State != DisplayExited {
		t.Fatalf("exited state = %+v", got)
	}
	if got := byName["orphan"]; got.Declaration != DeclarationMissing || got.Runtime != RuntimeOrphaned || got.State != DisplayOrphaned {
		t.Fatalf("orphan state = %+v", got)
	}
}

func TestResolveSpaceFullDiffDrift(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveBox(t, "default", "coder")
	r := testResolver([]container.Container{{Name: "coder", Status: "Up", Image: "old"}})
	r.InspectActual = func(_ context.Context, cfg *agentbox.Config) (agentbox.ActualState, error) {
		return agentbox.ActualState{
			Exists:        true,
			Image:         "old",
			ReadOnlyWD:    !cfg.WorkdirWritable(),
			WorkdirSource: cfg.WorkdirSource(),
			WorkdirDest:   cfg.Workdir.ContainerPath(),
			Labels:        map[string]string{agentbox.LabelAgent: cfg.Agent},
			PolicyContent: []byte("policy"),
		}, nil
	}

	boxes, err := r.ResolveSpace(context.Background(), "default", FullDiff)
	if err != nil {
		t.Fatal(err)
	}
	b := boxes[0]
	if b.Drift != DriftNeedsRecreate || b.State != DisplayDrifted {
		t.Fatalf("unexpected drift state: %+v", b)
	}
}

func TestResolveSpaceInvalidDeclaration(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := saveBox(t, "default", "coder")
	path := cfg.Path()
	// Save rejects invalid schema versions, so write the invalid file directly.
	if err := os.WriteFile(path, []byte("schema_version: 999\nname: coder\nspace: default\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	boxes, err := testResolver(nil).ResolveSpace(context.Background(), "default", RuntimeSummary)
	if err != nil {
		t.Fatal(err)
	}
	if got := boxes[0]; got.Declaration != DeclarationInvalid || got.State != DisplayInvalid {
		t.Fatalf("invalid declaration state = %+v", got)
	}
}

func TestRuntimeInventoryIsAuthoritativeWithoutSessionProbes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveBox(t, "default", "coder")
	r := testResolver([]container.Container{{Name: "coder", Status: "Up 1 minute"}, {Name: "orphan", Status: "Exited (0)"}})
	r.ProbeSession = func(context.Context, string, string, bool) SessionInfo {
		t.Fatal("inventory probed a session")
		return SessionInfo{}
	}
	boxes, err := r.ResolveSpace(t.Context(), "default", RuntimeInventory)
	if err != nil || len(boxes) != 2 {
		t.Fatalf("inventory: %+v %v", boxes, err)
	}
	r.ListContainers = func(context.Context, string) ([]container.Container, error) {
		return nil, fmt.Errorf("container probe failed")
	}
	if _, err := r.ResolveSpace(t.Context(), "default", RuntimeInventory); err == nil {
		t.Fatal("inventory degraded a failed runtime probe")
	}
	r.ListSpaces = func(context.Context) ([]vmhost.Instance, error) { return nil, nil }
	if _, err := r.ResolveSpace(t.Context(), "default", RuntimeInventory); err == nil {
		t.Fatal("inventory treated missing VM as empty runtime")
	}
}

// A running session's build comes only from its holder's explicit answer to
// the stats handshake; a failure to ask is unknown, never current or other.
// The field is omitted for sessions that were not probed.
func TestSessionBuildFollowsTheHolderAnswer(t *testing.T) {
	for _, c := range []struct {
		err  error
		want SessionBuild
	}{
		{nil, SessionBuildCurrent},
		{fmt.Errorf("probe: %w", session.ErrBuildMismatch), SessionBuildOther},
		{errors.New("session stats unavailable: EOF"), SessionBuildUnknown},
		{context.DeadlineExceeded, SessionBuildUnknown},
	} {
		if got := sessionBuild(c.err); got != c.want {
			t.Errorf("%v: %s, want %s", c.err, got, c.want)
		}
	}
	for _, c := range []struct {
		info SessionInfo
		want string
	}{
		{SessionInfo{State: SessionRunning, Build: SessionBuildOther, Holder: "7@t"}, `{"state":"running","build":"other","holder":"7@t","exited_at":"0001-01-01T00:00:00Z"}`},
		{SessionInfo{State: SessionNone}, `{"state":"none","exited_at":"0001-01-01T00:00:00Z"}`},
	} {
		if got, err := json.Marshal(c.info); err != nil || string(got) != c.want {
			t.Errorf("%+v encoded %s %v", c.info, got, err)
		}
	}
}

// ResolveNamed and ResolveOne list the space once and run the per-box
// session probe, drift (inspection, policy, image) and conversation only for
// the requested identities; each result equals that box's ResolveSpace
// entry, in request order, with a missing name reported as missing.
func TestResolveNamedLimitsPerBoxWorkToTheNamedBoxes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, name := range []string{"alpha", "beta", "gamma"} {
		saveBox(t, "default", name)
	}
	containers := []container.Container{{Name: "alpha", Status: "Up"}, {Name: "beta", Status: "Up"}, {Name: "gamma", Status: "Exited (0)"}, {Name: "orphan", Status: "Up"}}
	spy := func(work map[string][]string) Resolver {
		r := testResolver(containers)
		list, probe, inspect := r.ListContainers, r.ProbeSession, r.InspectActual
		r.ListContainers = func(ctx context.Context, space string) ([]container.Container, error) {
			work["list"] = append(work["list"], space)
			return list(ctx, space)
		}
		r.ProbeSession = func(ctx context.Context, space, name string, running bool) SessionInfo {
			work["probe"] = append(work["probe"], name)
			return probe(ctx, space, name, running)
		}
		r.InspectActual = func(ctx context.Context, cfg *agentbox.Config) (agentbox.ActualState, error) {
			work["inspect"] = append(work["inspect"], cfg.Name)
			return inspect(ctx, cfg)
		}
		r.ComposePolicy = func(cfg *agentbox.Config) ([]byte, error) {
			work["policy"] = append(work["policy"], cfg.Name)
			return []byte("policy"), nil
		}
		r.ResolvedImage = func(cfg *agentbox.Config) (string, bool, error) {
			work["image"] = append(work["image"], cfg.Name)
			return cfg.Image, false, nil
		}
		r.Conversation = func(_ context.Context, b Box) *agentsession.Status {
			work["conversation"] = append(work["conversation"], b.Name)
			return nil
		}
		return r
	}
	whole := map[string][]string{}
	all, err := spy(whole).ResolveSpace(context.Background(), "default", FullDiff)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Box{}
	for _, b := range all {
		byName[b.Name] = b
	}
	work := map[string][]string{}
	got, err := spy(work).ResolveNamed(context.Background(), "default", []string{"gamma", "orphan", "alpha", "gamma", "nobody"}, FullDiff)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0].Name != "gamma" || got[1].Name != "orphan" || got[2].Name != "alpha" || got[3].Name != "nobody" {
		t.Fatalf("results: %+v", got)
	}
	for _, b := range got[:3] {
		if !reflect.DeepEqual(b, byName[b.Name]) {
			t.Fatalf("%s differs from its ResolveSpace entry:\n%+v\n%+v", b.Name, b, byName[b.Name])
		}
	}
	if b := got[3]; b.Declaration != DeclarationMissing || b.Runtime != RuntimeMissing || b.Drift != DriftUnknown || b.Session.State != SessionUnknown {
		t.Fatalf("missing name: %+v", b)
	}
	want := map[string][]string{
		"list":         {"default"},
		"probe":        {"alpha", "gamma", "orphan"},
		"inspect":      {"alpha", "gamma"},
		"policy":       {"alpha", "gamma"},
		"image":        {"alpha", "gamma"},
		"conversation": {"alpha", "gamma"},
	}
	for kind, names := range want {
		if got := slices.Sorted(slices.Values(work[kind])); !slices.Equal(got, names) {
			t.Errorf("%s ran for %v, want %v", kind, got, names)
		}
	}
	if len(work) != len(want) {
		t.Errorf("unexpected work: %v", work)
	}
	one := map[string][]string{}
	b, err := spy(one).ResolveOne(context.Background(), "default", "beta", FullDiff)
	if err != nil || !reflect.DeepEqual(b, byName["beta"]) {
		t.Fatalf("ResolveOne: %v %+v", err, b)
	}
	for _, kind := range []string{"probe", "inspect", "policy", "image", "conversation"} {
		if !slices.Equal(one[kind], []string{"beta"}) {
			t.Errorf("ResolveOne %s ran for %v", kind, one[kind])
		}
	}
}

// Section 7 of stop-box slice 1: the container decides first. A box that is
// not running is stopped whatever session files exist (its last exit or
// lost session stays in Session for the views); a running box keeps
// running, exited and lost.
func TestDisplayPutsTheContainerFirst(t *testing.T) {
	for _, runtime := range []RuntimeState{RuntimeRunning, RuntimeStopped, RuntimeMissing} {
		for _, session := range []SessionState{SessionNone, SessionRunning, SessionExited, SessionLost} {
			b := Box{Declaration: DeclarationDeclared, Runtime: runtime, Session: SessionInfo{State: session}}
			got := deriveDisplay(b)
			want := DisplayConfigured
			switch {
			case runtime == RuntimeStopped:
				want = DisplayStopped
			case runtime == RuntimeRunning && session == SessionLost:
				want = DisplayLost
			case runtime == RuntimeRunning && session == SessionExited:
				want = DisplayExited
			case runtime == RuntimeRunning:
				want = DisplayRunning
			case session == SessionLost:
				want = DisplayLost
			case session == SessionExited:
				want = DisplayExited
			}
			if got != want {
				t.Errorf("runtime %s session %s: %s, want %s", runtime, session, got, want)
			}
		}
	}
}

func TestResolveSpaceSummaryOmitsConversationWhenContainerListFails(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveBox(t, "default", "coder")
	r := testResolver(nil)
	reads := 0
	r.Conversation = func(context.Context, Box) *agentsession.Status {
		reads++
		return &agentsession.Status{Provider: "codex"}
	}

	boxes, err := r.ResolveSpaceSummary(t.Context(), "default")
	if err != nil || len(boxes) != 1 || boxes[0].Conversation == nil || reads != 1 {
		t.Fatalf("conversation for a successful list = %+v, reads=%d, err=%v", boxes, reads, err)
	}

	r.ListContainers = func(context.Context, string) ([]container.Container, error) {
		return nil, errors.New("engine unavailable")
	}
	boxes, err = r.ResolveSpaceSummary(t.Context(), "default")
	if err != nil || len(boxes) != 1 {
		t.Fatalf("failed list = %+v, %v", boxes, err)
	}
	box := boxes[0]
	if box.Name != "coder" || box.Runtime != RuntimeUnavailable || box.State != DisplayUnavailable || box.Conversation != nil || reads != 1 {
		t.Fatalf("failed list row = %+v, conversation reads = %d", box, reads)
	}
}

func TestOptionalHolderSummaryKeepsResponsivePeer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		boxes := []Box{
			{Name: "silent", Session: SessionInfo{State: SessionRunning, Build: SessionBuildUnknown}},
			{Name: "responding", Session: SessionInfo{State: SessionRunning, Build: SessionBuildUnknown}},
		}
		silent := make(chan struct{}, 1)
		r := Resolver{
			HolderStats: func(ctx context.Context, name string) (SessionBuild, session.Stats) {
				if name == "responding" {
					return SessionBuildCurrent, session.Stats{}
				}
				silent <- struct{}{}
				<-ctx.Done()
				return SessionBuildUnknown, session.Stats{}
			},
		}
		// The optional deadline advances only once the readers have settled.
		got, err := r.enrichSessionSummary(t.Context(), slices.Clone(boxes))
		if err != nil || len(got) != 2 || got[0].Session.Build != SessionBuildUnknown || got[1].Session.Build != SessionBuildCurrent {
			t.Fatalf("summary = %+v, %v", got, err)
		}
		select {
		case <-silent:
		default:
			t.Fatal("summary skipped the silent holder")
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { _, err := r.enrichSessionSummary(ctx, slices.Clone(boxes)); done <- err }()
		select {
		case <-silent:
			cancel()
		case err := <-done:
			t.Fatalf("summary ended before cancellation: %v", err)
		}
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled summary = %v", err)
		}
	})
}

func TestHelperChangeInReadOnlyView(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveBox(t, "default", "coder")
	for _, tc := range []struct {
		name, policy, helper string
		action               DriftState
	}{
		{"same", "policy", "rust", DriftInSync}, {"unobserved", "policy", "", DriftInSync},
		{"family", "policy", "go", DriftInSync}, {"policy and family", "old", "go", DriftNeedsRestart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := testResolver([]container.Container{{Name: "coder", Status: "Exited (0)"}})
			inspect := r.InspectActual
			r.InspectActual = func(ctx context.Context, cfg *agentbox.Config) (agentbox.ActualState, error) {
				a, err := inspect(ctx, cfg)
				a.PolicyContent, a.InstalledHelper = []byte(tc.policy), tc.helper
				return a, err
			}
			b, err := r.ResolveOne(t.Context(), "default", "coder", FullDiff)
			if err != nil || b.Drift != tc.action {
				t.Fatalf("lifecycle: %s, %v", b.Drift, err)
			}
			b, err = r.ResolveOneView(t.Context(), "default", "coder", FullDiff)
			if err != nil {
				t.Fatal(err)
			}
			reason := false
			for _, r := range b.Reasons {
				if r.Code == ReasonHelperRecreate {
					reason = r.Message == agentbox.DefaultHelperChange
				}
			}
			pending := tc.helper == "go"
			if reason != pending || (b.Drift == DriftNeedsRecreate) != pending || (b.State == DisplayDrifted) != pending ||
				b.DiffPlan.NeedsRecreate || b.DiffPlan.NeedsRestart != (tc.action == DriftNeedsRestart) {
				t.Fatalf("read-only view: %+v, plan %+v", b, b.DiffPlan)
			}
		})
	}
}

func TestHolderModelRequiresMatchingReadySession(t *testing.T) {
	selection := &session.ModelSelection{Model: "opus", Effort: "medium", Source: "claude argv"}
	const holderStats = "ea6011028fedf231"
	for _, tc := range []struct {
		name, markerDigest, statsDigest string
		build                           SessionBuild
		want                            *session.ModelSelection
	}{
		{"ready", holderStats, holderStats, SessionBuildCurrent, selection},
		{"still starting", holderStats, "", SessionBuildUnknown, nil},
		{"another holder", holderStats, "77d8834bd1c14801", SessionBuildCurrent, nil},
		{"other build", holderStats, holderStats, SessionBuildOther, nil},
		{"older marker", "", holderStats, SessionBuildCurrent, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := SessionInfo{
				State: SessionRunning, Build: SessionBuildUnknown,
				modelStatsSession: tc.markerDigest, ModelSelection: selection,
			}
			stats := session.Stats{Session: tc.statsDigest}
			direct := info
			direct.acceptHolderStats(tc.build, stats)
			if direct.Build != tc.build || direct.ModelSelection != tc.want {
				t.Fatalf("direct probe: build %s, selection %+v, want %s and %+v", direct.Build, direct.ModelSelection, tc.build, tc.want)
			}

			r := Resolver{HolderStats: func(context.Context, string) (SessionBuild, session.Stats) {
				return tc.build, stats
			}}
			boxes, err := r.enrichSessionSummary(t.Context(), []Box{{Name: "coder", Session: info}})
			if err != nil {
				t.Fatal(err)
			}
			deferred := boxes[0].Session
			if deferred.Build != tc.build || deferred.ModelSelection != tc.want {
				t.Fatalf("deferred probe: build %s, selection %+v, want %s and %+v", deferred.Build, deferred.ModelSelection, tc.build, tc.want)
			}
		})
	}
}

// A stop withdraws the box's forwards and the next start restores them, so a
// stopped box with declared ports is stopped, not drifted.
func TestStoppedBoxWithDeclaredPortsIsNotDrifted(t *testing.T) {
	for _, tc := range []struct {
		status string
		state  DisplayState
		drift  DriftState
	}{
		{"Up 10 seconds", DisplayDrifted, DriftLiveOnly},
		{"Exited (0)", DisplayStopped, DriftInSync},
	} {
		t.Run(tc.status, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			cfg := saveBox(t, "default", "coder")
			cfg.Ports = []agentbox.Port{{Published: 3000, Target: 3000}}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			r := testResolver([]container.Container{{Name: "coder", Status: tc.status, Image: "img"}})
			inspect := r.InspectActual
			r.InspectActual = func(ctx context.Context, c *agentbox.Config) (agentbox.ActualState, error) {
				actual, err := inspect(ctx, c)
				actual.Stopped = tc.drift == DriftInSync
				return actual, err
			}
			boxes, err := r.ResolveSpace(t.Context(), "default", FullDiff)
			if err != nil {
				t.Fatal(err)
			}
			if b := boxes[0]; b.State != tc.state || b.Drift != tc.drift {
				t.Fatalf("state %s drift %s (plan %+v)", b.State, b.Drift, b.DiffPlan)
			}
		})
	}
}

func TestHolderLaunchPolicyNeedsMatchingRunAndReadyStats(t *testing.T) {
	run := session.RunIdentity{ContainerID: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", PID: 50, StartedAt: "2026-12-21T12:00:00Z"}
	const token = "0123456789abcdef0123456789abcdef"
	const digest = "ea6011028fedf231"
	for _, tc := range []struct {
		name    string
		policy  string
		tracked bool
		change  func(*SessionInfo, *session.RunIdentity, *session.Stats)
		want    bool
	}{
		{name: "unmanaged", policy: "unmanaged", want: true},
		{name: "tracked override", policy: "new", tracked: true, want: true},
		{name: "new container run", policy: "new", tracked: true, change: func(_ *SessionInfo, run *session.RunIdentity, _ *session.Stats) { run.PID++ }},
		{name: "other holder", policy: "unmanaged", change: func(_ *SessionInfo, _ *session.RunIdentity, s *session.Stats) { s.Session = "another" }},
		{name: "missing marker identity", policy: "unmanaged", change: func(i *SessionInfo, _ *session.RunIdentity, _ *session.Stats) { i.Holder = "" }},
		{name: "no mode proof", policy: "new", tracked: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selection := &session.ModelSelection{Model: "opus"}
			info := SessionInfo{State: SessionRunning, Build: SessionBuildUnknown, Holder: "holder", LaunchToken: token,
				LaunchPolicy: tc.policy, Tracked: tc.tracked, launchRun: run, modelStatsSession: digest, ModelSelection: selection}
			current, stats := run, session.Stats{Session: digest}
			if tc.change != nil {
				tc.change(&info, &current, &stats)
			}
			check := func(got SessionInfo) {
				t.Helper()
				if tc.want {
					if got.LaunchPolicy != tc.policy || got.Tracked != tc.tracked || got.LaunchToken != token || got.ModelSelection != selection {
						t.Errorf("verified evidence missing: %+v", got)
					}
				} else if got.LaunchPolicy != "" || got.Tracked || got.LaunchToken != "" || got.ModelSelection != nil {
					t.Errorf("unverified evidence retained: %+v", got)
				}
			}
			direct := info
			direct.matchHolderRun(current)
			direct.acceptHolderStats(SessionBuildCurrent, stats)
			check(direct)
			r := Resolver{HolderStats: func(context.Context, string) (SessionBuild, session.Stats) { return SessionBuildCurrent, stats },
				HolderRun:    func(context.Context, string, string) session.RunIdentity { return current },
				Conversation: func(_ context.Context, b Box) *agentsession.Status { check(b.Session); return nil }}
			boxes, err := r.enrichSessionSummary(t.Context(), []Box{{Name: "coder", Session: info, Config: &agentbox.Config{Agent: "claude"}}})
			if err != nil {
				t.Fatal(err)
			}
			check(boxes[0].Session)
		})
	}
}

func TestHolderAfterControllerUpdateKeepsProvenAssociation(t *testing.T) {
	run := session.RunIdentity{ContainerID: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", PID: 50, StartedAt: "2026-12-21T12:00:00Z"}
	const token, digest = "0123456789abcdef0123456789abcdef", "ea6011028fedf231"
	for _, tc := range []struct {
		name    string
		build   SessionBuild
		stats   string
		changed bool
		legacy  bool
		want    bool
	}{
		{"controller updated", SessionBuildOther, "", false, false, true},
		{"legacy marker with stats digest", SessionBuildOther, "", false, true, true},
		{"legacy marker with different digest", SessionBuildOther, "different", false, true, false},
		{"legacy marker with unknown holder", SessionBuildUnknown, "", false, true, false},
		{"different container", SessionBuildOther, "", true, false, false},
		{"different digest", SessionBuildOther, "different", false, false, false},
		{"unknown holder", SessionBuildUnknown, "", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := SessionInfo{State: SessionRunning, Build: SessionBuildUnknown, Holder: "holder", LaunchToken: token,
				LaunchPolicy: "keep", Tracked: true, launchRun: run, modelStatsSession: digest, ModelSelection: &session.ModelSelection{Model: "opus"}}
			if tc.legacy {
				info.LaunchPolicy, info.Tracked, info.launchRun = "", false, session.RunIdentity{}
			}
			current := run
			if tc.changed {
				current.PID++
			}
			stats := session.Stats{Session: tc.stats}
			check := func(got SessionInfo) {
				t.Helper()
				wantPolicy, wantTracked := "", false
				if tc.want && !tc.legacy {
					wantPolicy, wantTracked = "keep", true
				}
				if (got.LaunchToken == token) != tc.want || got.LaunchPolicy != wantPolicy || got.Tracked != wantTracked || got.ModelSelection != nil || got.Build != tc.build {
					t.Fatalf("association after controller update: %+v", got)
				}
			}
			direct := info
			direct.matchHolderRun(current)
			direct.acceptHolderStats(tc.build, stats)
			check(direct)
			r := Resolver{HolderStats: func(context.Context, string) (SessionBuild, session.Stats) { return tc.build, stats },
				HolderRun: func(context.Context, string, string) session.RunIdentity { return current }}
			boxes, err := r.enrichSessionSummary(t.Context(), []Box{{Name: "coder", Session: info}})
			if err != nil {
				t.Fatal(err)
			}
			check(boxes[0].Session)
		})
	}
}
