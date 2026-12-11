package agentsession

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/strictyaml"
)

func TestOpenCodeCompactionEvidenceUsesTheForegroundRoot(t *testing.T) {
	const root = "ses_0123456789abCdEf0123456789"
	const other = "ses_1123456789abCdEf0123456789"
	const gen = uint64(7)
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	r := Record{
		IDFormat: agentprofile.SessionIDFormatOpenCode, Launch: &Launch{Generation: gen},
		Current: &Current{ID: root, Generation: gen},
	}
	r.Apply(observe.Result{
		Cursor: observe.Cursor{Generation: gen, K: 1, Offset: 50},
		Observations: []observe.Observation{
			{Event: observe.OpenCodeRuntime, SessionID: other, PID: 1, OpenCodeSample: 1, OpenCodeRouteVerified: true, Generation: gen, K: 1, Offset: 10, AgentTS: now},
			{Event: observe.OpenCodeCompacted, SessionID: other, Generation: gen - 1, K: 1, Offset: 20, AgentTS: now.Add(time.Second)},
			{Event: observe.OpenCodeCompacted, SessionID: other, Generation: gen, K: 1, Offset: 30, AgentTS: now},
			{Event: observe.OpenCodeCompacted, SessionID: root, Generation: gen, K: 1, Offset: 40, AgentTS: now.Add(time.Second)},
			{Event: observe.OpenCodeCompacted, SessionID: other, Generation: gen, K: 1, Offset: 50, AgentTS: now.Add(time.Second), Subagent: true},
		},
	}, Fold{})
	view := observedView(r.Observed)
	got := view.Compaction
	if got == nil || got.Session != other || !got.At.Equal(now) || r.Current.ID != root {
		t.Fatalf("compaction: %+v", got)
	}
	if view.OpenCodeRoot != other {
		t.Fatalf("foreground root = %q after a switch with no prompt", view.OpenCodeRoot)
	}
	r.Apply(observe.Result{
		Cursor: observe.Cursor{Generation: gen, K: 1, Offset: 70},
		Observations: []observe.Observation{
			{Event: observe.OpenCodeRuntime, PID: 1, OpenCodeSample: 3, OpenCodeRouteVerified: true, Generation: gen, K: 1, Offset: 60, AgentTS: now.Add(time.Second)},
			{Event: observe.OpenCodeRuntime, SessionID: other, PID: 1, OpenCodeSample: 2, OpenCodeRouteVerified: true, Generation: gen, K: 1, Offset: 70, AgentTS: now},
		},
	}, Fold{})
	if got := observedView(r.Observed).OpenCodeRoot; got != "" {
		t.Fatalf("leaving the selected root kept stale proof %q", got)
	}
}

func TestOpenCodeLearnsAndResumesByExactID(t *testing.T) {
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	const id = "ses_0123456789abCdEf0123456789"
	fresh, err := Argv(profile, KindLearn, "", []string{"--model", "test/model"})
	if err != nil || !slices.Equal(fresh, []string{"opencode", "--auto", "--model", "test/model"}) {
		t.Fatalf("fresh argv = %q, err = %v", fresh, err)
	}
	resume, err := Argv(profile, KindResume, id, []string{"--model", "test/model"})
	if err != nil || !slices.Equal(resume, []string{"opencode", "--session", id, "--auto", "--model", "test/model"}) {
		t.Fatalf("resume argv = %q, err = %v", resume, err)
	}
	if _, err := Argv(profile, KindResume, "12345678-9abc-4def-b012-3456789abcde", nil); err == nil {
		t.Fatal("an OpenCode launch accepted a UUID")
	}
}

func TestOpenCodeManualArguments(t *testing.T) {
	profile, err := agentprofile.Lookup("opencode")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-s", "root"}, "-s"},
		{[]string{"-s=root"}, "-s"},
		{[]string{"-sroot"}, "-s"},
		{[]string{"--session=root"}, "--session"},
		{[]string{"--continue"}, "--continue"},
		{[]string{"-c"}, "-c"},
		{[]string{"--fork"}, "--fork"},
		{[]string{"--mini"}, "--mini"},
		{[]string{"--mini=false", "./project"}, "--mini"},
		{[]string{"--port=0"}, "--port"},
		{[]string{"--hostname", "localhost"}, "--hostname"},
		{[]string{"--mdns"}, "--mdns"},
		{[]string{"--no-mdns", "./project"}, ""},
		{[]string{"--log-level", "DEBUG", "attach", "https://example.test"}, "attach"},
		{[]string{"--print-logs", "true", "run", "message"}, "run"},
		{[]string{"--prompt", "run", "./project"}, ""},
		{[]string{"--model", "run", "./project"}, ""},
		{[]string{"-m/test/session", "./project"}, ""},
		{[]string{"-mc"}, "-c"},
		{[]string{"--s=root"}, "--s"},
		{[]string{"--cors", "run", "./project"}, "run"},
		{[]string{"./run", "--prompt=attach"}, ""},
		{[]string{"./project", "-c"}, "-c"},
		{[]string{"--", "run"}, ""},
	} {
		if got := ReservedArg(profile.Session, tc.args); got != tc.want {
			t.Errorf("ReservedArg(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestOpenCodePromptPairsSurviveSeparatedReads(t *testing.T) {
	const sessionA = "ses_0123456789abCdEf0123456789"
	const sessionB = "ses_0123456789acCdEf0123456789"
	const promptA = "msg_0123456789abCdEf0123456789"
	const promptB = "msg_0123456789acCdEf0123456789"
	const promptC = "msg_0123456789adCdEf0123456789"
	const promptD = "msg_0123456789aeCdEf0123456789"
	const promptE = "msg_0123456789afCdEf0123456789"
	const compaction = "msg_0123456789b0CdEf0123456789"
	const nextTyped = "msg_0123456789b1CdEf0123456789"
	t0 := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	for _, reversed := range []bool{false, true} {
		t.Run(fmt.Sprint(reversed), func(t *testing.T) {
			box := "open"
			useConfig(t)
			l := lockFor(t, box)
			r := NewRecord(Scope{Account: "shared", Provider: "opencode", IDFormat: agentprofile.SessionIDFormatOpenCode})
			if err := r.Allocate(KindLearn, t0); err != nil {
				t.Fatal(err)
			}
			read := func(event, session, prompt string, pid int, seen time.Time) {
				offset := int64(1)
				if r.Observed != nil {
					var c observe.Cursor
					if err := c.UnmarshalText(r.Observed.Applied); err != nil {
						t.Fatal(err)
					}
					offset = c.Offset + 1
				}
				r.Apply(observe.Result{Cursor: observe.Cursor{Generation: 1, Offset: offset}, Observations: []observe.Observation{{
					Generation: 1, Offset: offset, Event: event, PID: pid, SessionID: session, PromptID: prompt,
					AgentTS: seen, ReadAt: t0.Add(time.Minute),
				}}}, Fold{})
				if err := Save(l, r); err != nil {
					t.Fatal(err)
				}
				var ok bool
				var err error
				r, ok, err = Load("work", box)
				if err != nil || !ok {
					t.Fatalf("reload: %v, %v", ok, err)
				}
			}
			a, b := observe.OpenCodeCandidate, observe.OpenCodeForeground
			if reversed {
				a, b = b, a
			}
			read(a, sessionA, promptA, 100, t0)
			read(b, sessionA, promptA, 101, t0)
			if r.Target() != "" {
				t.Fatal("an unpaired or sibling-worker observation selected a root")
			}
			read(b, sessionA, promptA, 100, t0)
			if r.Target() != sessionA || r.Assigned.Source != AssignedLearned {
				t.Fatalf("paired target = %q", r.Target())
			}
			read("opencode_explicit", sessionB, promptB, 100, t0.Add(time.Second))
			read(observe.OpenCodeForeground, sessionB, promptB, 100, t0.Add(time.Second))
			read("opencode_delivery", sessionB, promptB, 100, t0.Add(time.Second))
			if r.Target() != sessionA {
				t.Fatal("an explicit-ID prompt selected another root")
			}
			read(a, sessionB, promptC, 100, t0.Add(2*time.Second))
			read(observe.OpenCodeForeground, sessionB, compaction, 100, t0.Add(4*time.Second))
			if r.Target() != sessionA {
				t.Fatal("compaction without a server candidate selected another root")
			}
			read(b, sessionB, promptC, 100, t0.Add(2*time.Second))
			read(a, sessionA, promptD, 100, t0)
			read(b, sessionA, promptD, 100, t0)
			if r.Target() != sessionB {
				t.Fatal("the current typed prompt was lost or superseded by an older prompt")
			}
			read(a, "", promptE, 100, t0.Add(3*time.Second))
			read(b, "", promptE, 100, t0.Add(3*time.Second))
			if !r.OpenCodeUnsupported || r.Target() != sessionB {
				t.Fatal("unsupported ID should leave the last valid target")
			}
			read(a, sessionA, nextTyped, 100, t0.Add(5*time.Second))
			read(b, sessionA, nextTyped, 100, t0.Add(5*time.Second))
			if r.OpenCodeUnsupported || r.Target() != sessionA {
				t.Fatal("a later paired prompt did not supersede the earlier root")
			}
		})
	}
}

func TestOpenCodeMixedHistoryAndDowngrade(t *testing.T) {
	box := "open"
	useConfig(t)
	l := lockFor(t, box)
	t0 := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	uuid := Scope{Account: "shared", Provider: "codex"}
	open := Scope{Account: "shared", Provider: "opencode", IDFormat: agentprofile.SessionIDFormatOpenCode}
	r := NewRecord(uuid)
	addSwitch := func(a, b string) {
		r.LastGeneration++
		r.Assigned = &Assigned{ID: a, At: t0, Source: AssignedLearned}
		r.Current = &Current{ID: b, At: t0, ReadAt: t0, Generation: r.LastGeneration}
		if err := r.Allocate(KindResume, t0); err != nil {
			t.Fatal(err)
		}
		r.Launch.State = StateClosed
		if err := Save(l, r); err != nil {
			t.Fatal(err)
		}
	}
	rebind := func(scope Scope) {
		var err error
		r, err = LoadLocked(l, scope, t0)
		if err != nil || r.Target() != "" || r.IDFormat != scope.IDFormat {
			t.Fatalf("rebind: %+v, %v", r, err)
		}
	}
	const uuidA = "12345678-9abc-4def-b012-3456789abcde"
	const uuidB = "12345678-9abc-4def-b012-3456789abcdf"
	const openA = "ses_0123456789abCdEf0123456789"
	const openB = "ses_0123456789acCdEf0123456789"
	addSwitch(uuidA, uuidB)
	rebind(open)
	addSwitch(openA, openB)
	rebind(uuid)
	want := []Previous{
		{ID: uuidA, To: uuidB, EndedAt: t0, Why: WhySwitched},
		{ID: uuidB, EndedAt: t0, Why: WhyAccountChanged},
		{ID: openA, To: openB, EndedAt: t0, Why: WhySwitched, IDFormat: open.IDFormat},
		{ID: openB, EndedAt: t0, Why: WhyAccountChanged, IDFormat: open.IDFormat},
	}
	reread, ok, err := Load("work", box)
	if err != nil || !ok || !reflect.DeepEqual(reread.Previous, want) {
		t.Fatalf("mixed history = %+v, %v", reread, err)
	}
	var old struct {
		SchemaVersion  int    `yaml:"schema_version"`
		Account        string `yaml:"account"`
		Provider       string `yaml:"provider"`
		LastGeneration uint64 `yaml:"last_generation"`
		Previous       []struct {
			ID      string    `yaml:"id"`
			To      string    `yaml:"to"`
			Why     string    `yaml:"why"`
			EndedAt time.Time `yaml:"ended_at"`
		} `yaml:"previous"`
	}
	raw := []byte(fmt.Sprintf("schema_version: 1\naccount: shared\nprovider: codex\nlast_generation: 4\nprevious:\n  - id: %s\n    id_format: opencode_session\n", openA))
	if err := strictyaml.Decode(raw, &old); err == nil || !strings.Contains(err.Error(), "id_format") {
		t.Fatalf("strict old decoder error = %v", err)
	}
}
