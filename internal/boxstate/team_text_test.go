package boxstate

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

const (
	testTeamCurrent = "a38ce884842e"
	testTeamOld     = "3451531ac8fe"
)

func teamLabels(version string) string {
	labels := agentbox.LabelAgentbox + "=box," + agentbox.LabelAgent + "=codex"
	if version != "" {
		labels += "," + agentbox.LabelTeamText + "=" + version
	}
	return labels
}

func teamBox(runtime RuntimeState, labels string, mutate func(*agentbox.Config)) Box {
	cfg := &agentbox.Config{Name: "box", Space: "default", Agent: "codex", Account: "default"}
	if mutate != nil {
		mutate(cfg)
	}
	b := Box{Space: "default", Name: "box", Declaration: DeclarationDeclared, Runtime: runtime, Config: cfg}
	if runtime == RuntimeRunning || runtime == RuntimeStopped {
		b.Container = &container.Container{Name: "box", Labels: labels}
	}
	return b
}

func TestClassifyTeamTextValues(t *testing.T) {
	optOut := func(c *agentbox.Config) { c.NoDefaultPrompt = true }
	for _, tc := range []struct {
		name   string
		box    Box
		value  string
		status TeamTextStatus
	}{
		{"current", teamBox(RuntimeRunning, teamLabels(testTeamCurrent), nil), testTeamCurrent, TeamTextCurrent},
		{"stopped current", teamBox(RuntimeStopped, teamLabels(testTeamCurrent), nil), testTeamCurrent, TeamTextCurrent},
		{"outdated", teamBox(RuntimeRunning, teamLabels(testTeamOld), nil), testTeamOld + " outdated", TeamTextOutdated},
		{"legacy", teamBox(RuntimeRunning, teamLabels(""), nil), "legacy outdated", TeamTextLegacy},
		{"legacy opted out", teamBox(RuntimeStopped, teamLabels(""), optOut), "disabled", TeamTextDisabled},
		{"current opted out", teamBox(RuntimeRunning, teamLabels(testTeamCurrent), optOut), testTeamCurrent + " disabled", TeamTextDisabled},
		{"outdated opted out", teamBox(RuntimeRunning, teamLabels(testTeamOld), optOut), testTeamOld + " outdated disabled", TeamTextDisabled},
		{"not installed", teamBox(RuntimeMissing, "", nil), "not installed", TeamTextNotInstalled},
		{"not installed opted out", teamBox(RuntimeMissing, "", optOut), "not installed", TeamTextNotInstalled},
		{"space stopped", teamBox(RuntimeUnavailable, "", nil), "? unknown", TeamTextUnknown},
		{"runtime unknown", teamBox(RuntimeUnknown, "", nil), "? unknown", TeamTextUnknown},
		{"agentless", teamBox(RuntimeRunning, teamLabels(""), func(c *agentbox.Config) { c.Agent, c.Account = "none", "none" }), "—", TeamTextInapplicable},
		{"no team skill", teamBox(RuntimeRunning, teamLabels(""), func(c *agentbox.Config) { c.NoTeamSkill = true }), "—", TeamTextInapplicable},
		{"custom profile", teamBox(RuntimeRunning, teamLabels(""), func(c *agentbox.Config) { c.Agent = "my-agent" }), "—", TeamTextInapplicable},
		{"orphan with label", Box{Declaration: DeclarationMissing, Runtime: RuntimeOrphaned, Container: &container.Container{Labels: teamLabels(testTeamOld)}}, testTeamOld + " outdated", TeamTextOutdated},
		{"orphan without label", Box{Declaration: DeclarationMissing, Runtime: RuntimeOrphaned, Container: &container.Container{Labels: teamLabels("")}}, "—", TeamTextInapplicable},
		{"invalid without label", Box{Declaration: DeclarationInvalid, Runtime: RuntimeRunning, Container: &container.Container{Labels: teamLabels("")}}, "? unknown", TeamTextUnknown},
		{"invalid while space stopped", Box{Declaration: DeclarationInvalid, Runtime: RuntimeUnknown}, "? unknown", TeamTextUnknown},
		{"malformed stamp", teamBox(RuntimeRunning, teamLabels("bad-stamp"), nil), "? unknown", TeamTextUnknown},
		{"uppercase stamp", teamBox(RuntimeRunning, teamLabels("A38CE884842E"), nil), "? unknown", TeamTextUnknown},
		{"long stamp", teamBox(RuntimeStopped, teamLabels(testTeamCurrent+"0"), nil), "? unknown", TeamTextUnknown},
		{"malformed stamp opted out", teamBox(RuntimeRunning, teamLabels("bad-stamp"), optOut), "? unknown", TeamTextUnknown},
		{"orphan with malformed label", Box{Declaration: DeclarationMissing, Runtime: RuntimeOrphaned, Container: &container.Container{Labels: teamLabels("bad-stamp")}}, "? unknown", TeamTextUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyTeamText(tc.box, testTeamCurrent)
			if got.Installed != "" && !validTeamTextVersion(got.Installed) {
				t.Fatalf("team text records %q as a version", got.Installed)
			}
			if got.Value() != tc.value || got.Status != tc.status || got.Reason != "" {
				t.Fatalf("team text = %+v (%q), want %q %s without reason", got, got.Value(), tc.value, tc.status)
			}
		})
	}
}

func TestClassifyTeamTextFollowsEveryBuiltinAgent(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "opencode", "agy", "pi"} {
		b := teamBox(RuntimeRunning, teamLabels(testTeamCurrent), func(c *agentbox.Config) { c.Agent = agent })
		if got := classifyTeamText(b, testTeamCurrent); got.Status != TeamTextCurrent {
			t.Errorf("%s team text = %+v, want current", agent, got)
		}
	}
}

func TestObserveTeamTextPriorityAndReasons(t *testing.T) {
	damage := &agentbox.TeamTextDamage{Box: "box", Space: "default"}
	other := errors.New("agentbox name is invalid")
	codex := errors.New("A mount covers /etc/codex/requirements.toml. To keep your mount, set --no-default-prompt.")
	programs := errors.New("This VM's copy of the box programs is damaged. Run yoloctl space recreate default.")
	optOut := func(c *agentbox.Config) { c.NoDefaultPrompt = true }
	for _, tc := range []struct {
		name          string
		box           Box
		damage, codex error
		programSet    error
		value, reason string
		status        TeamTextStatus
	}{
		{name: "healthy", box: teamBox(RuntimeRunning, teamLabels(testTeamCurrent), nil), value: testTeamCurrent, status: TeamTextCurrent},
		{name: "damaged", box: teamBox(RuntimeRunning, teamLabels(testTeamCurrent), nil), damage: damage, codex: codex,
			value: testTeamCurrent + " damaged", reason: damage.Error(), status: TeamTextDamaged},
		{name: "damaged outdated over opt-out", box: teamBox(RuntimeStopped, teamLabels(testTeamOld), optOut), damage: damage,
			value: testTeamOld + " outdated damaged", reason: damage.Error(), status: TeamTextDamaged},
		{name: "damaged with damaged program set", box: teamBox(RuntimeRunning, teamLabels(testTeamCurrent), nil), damage: damage, programSet: programs,
			value: testTeamCurrent + " damaged", reason: programs.Error(), status: TeamTextDamaged},
		{name: "opt-out over unavailable", box: teamBox(RuntimeRunning, teamLabels(testTeamCurrent), optOut), codex: codex,
			value: testTeamCurrent + " disabled", status: TeamTextDisabled},
		{name: "unavailable outdated", box: teamBox(RuntimeRunning, teamLabels(testTeamOld), nil), codex: codex,
			value: testTeamOld + " outdated unavailable", reason: codex.Error(), status: TeamTextUnavailable},
		// A shared pre-v1 bind: the private-copy check finds nothing, and
		// without a version there is no projection to call unavailable.
		{name: "shared legacy bind", box: teamBox(RuntimeRunning, teamLabels(""), nil), codex: codex,
			value: "legacy outdated", status: TeamTextLegacy},
		{name: "shared legacy bind opted out", box: teamBox(RuntimeStopped, teamLabels(""), optOut),
			value: "disabled", status: TeamTextDisabled},
		// A private bind whose stamp is missing or malformed is damage the
		// label alone cannot show.
		{name: "unstamped private bind", box: teamBox(RuntimeRunning, teamLabels(""), nil), damage: damage,
			value: "damaged", reason: damage.Error(), status: TeamTextDamaged},
		{name: "unstamped private bind opted out", box: teamBox(RuntimeStopped, teamLabels(""), optOut), damage: damage,
			value: "damaged", reason: damage.Error(), status: TeamTextDamaged},
		{name: "unstamped private bind with damaged program set", box: teamBox(RuntimeRunning, teamLabels(""), nil), damage: damage, programSet: programs,
			value: "damaged", reason: programs.Error(), status: TeamTextDamaged},
		{name: "malformed stamp damaged", box: teamBox(RuntimeRunning, teamLabels("bad-stamp"), nil), damage: damage, codex: codex,
			value: "damaged", reason: damage.Error(), status: TeamTextDamaged},
		{name: "malformed stamp unobserved", box: teamBox(RuntimeRunning, teamLabels("bad-stamp"), nil), codex: codex,
			value: "? unknown", status: TeamTextUnknown},
		{name: "another error proves nothing", box: teamBox(RuntimeRunning, teamLabels(testTeamCurrent), nil), damage: other,
			value: testTeamCurrent, status: TeamTextCurrent},
		{name: "no container observes nothing", box: teamBox(RuntimeMissing, "", nil), damage: damage, codex: codex,
			value: "not installed", status: TeamTextNotInstalled},
		{name: "unlisted container observes nothing", box: teamBox(RuntimeUnavailable, "", nil), damage: damage, codex: codex,
			value: "? unknown", status: TeamTextUnknown},
		{name: "outside v1 observes nothing", box: teamBox(RuntimeRunning, teamLabels(""), func(c *agentbox.Config) { c.NoTeamSkill = true }), damage: damage,
			value: "—", status: TeamTextInapplicable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.box
			if tc.programSet != nil {
				b.programSetDamage = func() error { return tc.programSet }
			}
			b.TeamText = classifyTeamText(b, testTeamCurrent)
			b.ObserveTeamText(tc.damage, tc.codex)
			if got := b.TeamText; got.Value() != tc.value || got.Status != tc.status || got.Reason != tc.reason {
				t.Fatalf("team text = %+v (%q), want %q %s reason %q", got, got.Value(), tc.value, tc.status, tc.reason)
			}
		})
	}
}

func TestResolveSpaceTeamTextFromListedLabelsOnly(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveBox(t, "default", "current")
	saveBox(t, "default", "old")
	saveBox(t, "default", "legacy")
	saveBox(t, "default", "fresh")
	r := testResolver([]container.Container{
		{Name: "current", Status: "Up 1 minute", Image: "img", Labels: teamLabels(testTeamCurrent)},
		{Name: "old", Status: "Exited (0)", Image: "img", Labels: teamLabels(testTeamOld)},
		{Name: "legacy", Status: "Up 1 minute", Image: "img", Labels: teamLabels("")},
	})
	r.TeamTextVersion = func() string { return testTeamCurrent }
	r.InspectActual = func(context.Context, *agentbox.Config) (agentbox.ActualState, error) {
		t.Fatal("a summary read must not inspect containers")
		return agentbox.ActualState{}, nil
	}

	boxes, err := r.ResolveSpace(context.Background(), "default", RuntimeSummary)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]TeamText{
		"current": {Installed: testTeamCurrent, Current: testTeamCurrent, Status: TeamTextCurrent},
		"old":     {Installed: testTeamOld, Current: testTeamCurrent, Status: TeamTextOutdated},
		"legacy":  {Current: testTeamCurrent, Status: TeamTextLegacy},
		"fresh":   {Current: testTeamCurrent, Status: TeamTextNotInstalled},
	}
	for _, b := range boxes {
		if b.TeamText != want[b.Name] {
			t.Errorf("%s team text = %+v, want %+v", b.Name, b.TeamText, want[b.Name])
		}
	}

	// The drift and state a box shows do not depend on its team text.
	without := testResolver([]container.Container{
		{Name: "current", Status: "Up 1 minute", Image: "img"},
		{Name: "old", Status: "Exited (0)", Image: "img"},
		{Name: "legacy", Status: "Up 1 minute", Image: "img"},
	})
	plain, err := without.ResolveSpace(context.Background(), "default", FullDiff)
	if err != nil {
		t.Fatal(err)
	}
	r.InspectActual = without.InspectActual
	full, err := r.ResolveSpace(context.Background(), "default", FullDiff)
	if err != nil {
		t.Fatal(err)
	}
	for i := range full {
		if full[i].State != plain[i].State || full[i].Drift != plain[i].Drift || len(full[i].Reasons) != len(plain[i].Reasons) {
			t.Errorf("%s: team text changed state %s/%s drift %s/%s reasons %v/%v", full[i].Name,
				full[i].State, plain[i].State, full[i].Drift, plain[i].Drift, full[i].Reasons, plain[i].Reasons)
		}
	}
}

func TestResolveSpaceTeamTextUnknownWhileSpaceStopped(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveBox(t, "default", "coder")
	r := testResolver(nil)
	r.TeamTextVersion = func() string { return testTeamCurrent }
	r.ListSpaces = func(context.Context) ([]vmhost.Instance, error) {
		return []vmhost.Instance{{Name: "default", Status: "Stopped"}}, nil
	}
	boxes, err := r.ResolveSpace(context.Background(), "default", RuntimeSummary)
	if err != nil {
		t.Fatal(err)
	}
	if got := boxes[0].TeamText; got.Status != TeamTextUnknown || got.Value() != "? unknown" {
		t.Fatalf("team text = %+v, want unknown", got)
	}

	// A failed container listing cannot inspect either.
	r = testResolver(nil)
	r.TeamTextVersion = func() string { return testTeamCurrent }
	r.ListContainers = func(context.Context, string) ([]container.Container, error) {
		return nil, errors.New("nerdctl failed")
	}
	boxes, err = r.ResolveSpace(context.Background(), "default", RuntimeSummary)
	if err != nil {
		t.Fatal(err)
	}
	if got := boxes[0].TeamText; got.Status != TeamTextUnknown {
		t.Fatalf("team text after a failed listing = %+v, want unknown", got)
	}
}

func TestTeamTextJSONShape(t *testing.T) {
	data, err := json.Marshal(TeamText{Installed: testTeamOld, Current: testTeamCurrent, Status: TeamTextDamaged, Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), `{"installed":"3451531ac8fe","current":"a38ce884842e","status":"damaged","reason":"r"}`; got != want {
		t.Fatalf("team_text = %s, want %s", got, want)
	}
	data, _ = json.Marshal(TeamText{Status: TeamTextInapplicable})
	if got, want := string(data), `{"status":"inapplicable"}`; got != want {
		t.Fatalf("team_text = %s, want %s", got, want)
	}
}

func TestBoxDecodeWithoutTeamTextIsUnknown(t *testing.T) {
	// A controller built before team text serves no team_text.
	var old Box
	if err := json.Unmarshal([]byte(`{"space":"default","name":"box","state":"running"}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.TeamText != (TeamText{Status: TeamTextUnknown}) || old.Name != "box" || old.Space != "default" {
		t.Fatalf("decoded box = %+v", old)
	}
	want := TeamText{Installed: testTeamOld, Current: testTeamCurrent, Status: TeamTextOutdated}
	data, err := json.Marshal(Box{Space: "default", Name: "box", TeamText: want})
	if err != nil {
		t.Fatal(err)
	}
	var current Box
	if err := json.Unmarshal(data, &current); err != nil || current.TeamText != want {
		t.Fatalf("decoded team text = %+v (%v), want %+v", current.TeamText, err, want)
	}
}
