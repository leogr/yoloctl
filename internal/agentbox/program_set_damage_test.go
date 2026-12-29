package agentbox

import (
	"errors"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/browserbridge"
)

// stubSetDamage makes the read-only check of this VM's copy of the box
// programs return err, and counts how often it is asked.
func stubSetDamage(t *testing.T, err error) *int {
	t.Helper()
	calls := 0
	previous := currentSetDamageFn
	currentSetDamageFn = func() error {
		calls++
		return err
	}
	t.Cleanup(func() { currentSetDamageFn = previous })
	return &calls
}

var testSetDamage = browserbridge.DamagedCurrentSet{Err: errors.New("installed program set directory has missing or unexpected members")}

const wantSetDamage = "This VM's copy of the box programs is damaged. Run yoloctl space recreate default on the host. Accounts, conversations, box settings and host workdirs stay. Running sessions stop. Ephemeral workdirs, container images, each box’s .cache, files in memory (tmpfs) and files stored only in containers are lost. Every box then needs a start. Cause: installed program set directory has missing or unexpected members"

// The sentence is built in one place; the action form is chat's own line.
func TestDamagedProgramSetIsTheOneSentence(t *testing.T) {
	stubSetDamage(t, testSetDamage)
	err := DamagedProgramSet("default")
	if err == nil || err.Error() != wantSetDamage || !errors.As(err, new(browserbridge.DamagedCurrentSet)) {
		t.Fatalf("damage = %v\nwant %s", err, wantSetDamage)
	}
	chat := ProgramSetDamage{Space: "work", Action: "open chat", Cause: testSetDamage}.Error()
	if !strings.HasPrefix(chat, "This VM's copy of the box programs is damaged. To open chat, run yoloctl space recreate work on the host. Accounts, conversations,") {
		t.Fatalf("chat line = %s", chat)
	}
	if got := RecreateWarningFor("lab", "coder", err); got != "box coder was created before this version. "+wantSetDamage {
		t.Fatalf("launcher warning = %s", got)
	}
	const recreate = "box coder was created before this version; recreate it (yoloctl box recreate coder --space lab): data stored only inside the container is lost"
	if got := RecreateWarningFor("lab", "coder", nil); got != recreate || RecreateWarning("lab", "coder") != recreate {
		t.Fatalf("healthy launcher warning = %s", got)
	}
	// No damage, or anything that is not damage, gives nil.
	for _, other := range []error{nil, errors.New("read failed")} {
		stubSetDamage(t, other)
		if err := DamagedProgramSet("default"); err != nil {
			t.Fatalf("check result %v gave %v", other, err)
		}
	}
}

func TestLauncherRestartWarningNamesHostCommand(t *testing.T) {
	const want = "box coder runs an endpoint from before this version; restart it (yoloctl box restart coder --space lab) when nothing runs in it"
	if got := RestartWarning("lab", "coder"); got != want {
		t.Fatalf("restart warning = %q, want %q", got, want)
	}
}

func TestCodexRemediesProgramSetDamage(t *testing.T) {
	c := &Config{Name: "coder", Space: "default"}
	for _, remedy := range []struct {
		name     string
		run      func(*Config) error
		wantText string
	}{
		{
			name:     "mounts",
			run:      (*Config).CodexRequirementsMountsError,
			wantText: "Save files kept only in the container before running yoloctl box recreate coder --space default to apply the saved mounts.",
		},
		{
			name:     "verification",
			run:      (*Config).CodexRequirementsVerificationError,
			wantText: "Could not verify the Codex requirements for coder. Save files kept only in the container before running yoloctl box reconcile coder --space default --rebuild.",
		},
	} {
		t.Run(remedy.name, func(t *testing.T) {
			t.Run("damaged set", func(t *testing.T) {
				calls := stubSetDamage(t, testSetDamage)
				err := remedy.run(c)
				if err == nil || err.Error() != wantSetDamage || !errors.Is(err, testSetDamage) {
					t.Fatalf("damage = %v, want %q wrapping the damaged set", err, wantSetDamage)
				}
				if *calls != 1 {
					t.Fatalf("program set checked %d times, want 1", *calls)
				}
			})
			for _, control := range []struct {
				name string
				err  error
			}{
				{name: "healthy"},
				{name: "unrelated read error", err: errors.New("read failed")},
			} {
				t.Run(control.name, func(t *testing.T) {
					stubSetDamage(t, control.err)
					err := remedy.run(c)
					if err == nil || err.Error() != remedy.wantText {
						t.Errorf("remedy = %v, want %q", err, remedy.wantText)
					}
				})
			}
		})
	}
}

// A plan that needs a new container asks first, and on a damaged copy refuses
// with the sentence before any refusal that advises a box recreate, before
// image preparation and before the applier. A plan that needs no new
// container never asks.
func TestReconcileNamesTheSpaceRecreateBeforeANewContainer(t *testing.T) {
	c := validConfig()
	inSync := func() ActualState {
		return ActualState{Exists: true, BrowserMountVerified: true, Image: mustResolveImage(t, c), PolicyContent: mustCompose(t, c)}
	}
	for name, tc := range map[string]struct {
		actual ActualState
		start  bool
	}{
		"create":                 {actual: ActualState{}},
		"create at start":        {actual: ActualState{}, start: true},
		"image recreate":         {actual: func() ActualState { a := inSync(); a.Image = "img:OLD"; return a }()},
		"image recreate, start":  {actual: func() ActualState { a := inSync(); a.Image = "img:OLD"; return a }(), start: true},
		"program mount recreate": {actual: func() ActualState { a := inSync(); a.BrowserMountKnown = true; return a }()},
	} {
		t.Run(name, func(t *testing.T) {
			calls := stubSetDamage(t, testSetDamage)
			app := &fakeApplier{}
			prepared := false
			_, err := reconcile(t.Context(), c, &fakeInspector{state: tc.actual}, app, tc.start, func(bool) error { prepared = true; return nil })
			if err == nil || err.Error() != wantSetDamage {
				t.Fatalf("reconcile = %v\nwant %s", err, wantSetDamage)
			}
			if *calls != 1 || prepared || len(app.createCalls)+len(app.recreateCalls)+len(app.restartCalls) != 0 {
				t.Fatalf("asked %d times, prepared %v, applier %+v", *calls, prepared, app)
			}
			if tc.start {
				if err := CheckStart(t.Context(), c, &fakeInspector{state: tc.actual}); err == nil || err.Error() != wantSetDamage {
					t.Fatalf("CheckStart = %v", err)
				}
			}
			// The healthy control keeps today's behaviour: it never names the
			// space recreation.
			stubSetDamage(t, nil)
			if _, err := reconcile(t.Context(), c, &fakeInspector{state: tc.actual}, &fakeApplier{}, tc.start, nil); err != nil && strings.Contains(err.Error(), "space recreate") {
				t.Fatalf("healthy reconcile = %v", err)
			}
		})
	}
	for name, actual := range map[string]ActualState{
		"restart": func() ActualState { a := inSync(); a.PolicyContent = []byte("policy: OLD\n"); return a }(),
		"in sync": inSync(),
	} {
		calls := stubSetDamage(t, testSetDamage)
		app := &fakeApplier{}
		if _, err := Reconcile(t.Context(), c, &fakeInspector{state: actual}, app); err != nil || *calls != 0 {
			t.Fatalf("%s: reconcile = %v, asked %d times", name, err, *calls)
		}
		if err := CheckStart(t.Context(), c, &fakeInspector{state: actual}); err != nil || *calls != 0 {
			t.Fatalf("%s: CheckStart = %v, asked %d times", name, err, *calls)
		}
	}
}
