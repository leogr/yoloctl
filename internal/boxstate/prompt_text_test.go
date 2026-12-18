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

var (
	testTeamCurrent = agentbox.PromptTextVersion(agentbox.ModeSolo)
	testTeamOld     = "3451531ac8fe"
)

func teamLabels(version string) string {
	labels := agentbox.LabelAgentbox + "=box," + agentbox.LabelAgent + "=codex"
	if version != "" {
		labels += "," + agentbox.LabelPromptText + "=solo:" + version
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

func TestClassifyPromptTextValues(t *testing.T) {
	for _, tc := range []struct {
		name   string
		box    Box
		value  string
		status PromptTextStatus
	}{
		{"different mode", teamBox(RuntimeRunning, teamLabels(testTeamCurrent), func(c *agentbox.Config) { c.Features = []string{"yolo.team"} }), "solo " + testTeamCurrent + " different", PromptTextDifferent},
		{"old label", teamBox(RuntimeRunning, "yoloctl.team_text=beef0000abcd", nil), "legacy", PromptTextLegacy},
		{"current", teamBox(RuntimeRunning, teamLabels(testTeamCurrent), nil), "solo " + testTeamCurrent, PromptTextCurrent},
		{"stopped current", teamBox(RuntimeStopped, teamLabels(testTeamCurrent), nil), "solo " + testTeamCurrent, PromptTextCurrent},
		{"different", teamBox(RuntimeRunning, teamLabels(testTeamOld), nil), "solo " + testTeamOld + " different", PromptTextDifferent},
		{"legacy", teamBox(RuntimeRunning, teamLabels(""), nil), "legacy", PromptTextLegacy},
		{"solo not installed", teamBox(RuntimeMissing, "", nil), "solo not installed", PromptTextNotInstalled},
		{"space stopped", teamBox(RuntimeUnavailable, "", nil), "? unknown", PromptTextUnknown},
		{"runtime unknown", teamBox(RuntimeUnknown, "", nil), "? unknown", PromptTextUnknown},
		{"agentless", teamBox(RuntimeRunning, teamLabels(""), func(c *agentbox.Config) { c.Agent, c.Account = "none", "none" }), "—", PromptTextInapplicable},
		{"custom profile", teamBox(RuntimeRunning, teamLabels(""), func(c *agentbox.Config) { c.Agent = "my-agent" }), "legacy", PromptTextLegacy},
		{"orphan with label", Box{Declaration: DeclarationMissing, Runtime: RuntimeOrphaned, Container: &container.Container{Labels: teamLabels(testTeamOld)}}, "? unknown", PromptTextUnknown},
		{"orphan without label", Box{Declaration: DeclarationMissing, Runtime: RuntimeOrphaned, Container: &container.Container{Labels: teamLabels("")}}, "—", PromptTextInapplicable},
		{"invalid without label", Box{Declaration: DeclarationInvalid, Runtime: RuntimeRunning, Container: &container.Container{Labels: teamLabels("")}}, "? unknown", PromptTextUnknown},
		{"invalid while space stopped", Box{Declaration: DeclarationInvalid, Runtime: RuntimeUnknown}, "? unknown", PromptTextUnknown},
		{"malformed stamp", teamBox(RuntimeRunning, teamLabels("bad-stamp"), nil), "? unknown", PromptTextUnknown},
		{"uppercase stamp", teamBox(RuntimeRunning, teamLabels("A38CE884842E"), nil), "? unknown", PromptTextUnknown},
		{"long stamp", teamBox(RuntimeStopped, teamLabels(testTeamCurrent+"0"), nil), "? unknown", PromptTextUnknown},
		{"orphan with malformed label", Box{Declaration: DeclarationMissing, Runtime: RuntimeOrphaned, Container: &container.Container{Labels: teamLabels("bad-stamp")}}, "? unknown", PromptTextUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyPromptText(tc.box, agentbox.PromptTextVersion)
			if _, _, ok := agentbox.ParsePromptLabel(got.Mode + ":" + got.Installed); got.Installed != "" && !ok {
				t.Fatalf("prompt text records %q as a version", got.Installed)
			}
			if got.Value() != tc.value || got.Status != tc.status || got.Reason != "" {
				t.Fatalf("prompt text = %+v (%q), want %q %s without reason", got, got.Value(), tc.value, tc.status)
			}
		})
	}
}

func TestClassifyPromptTextFollowsEveryBuiltinAgent(t *testing.T) {
	for _, agent := range []string{"claude", "codex", "opencode", "agy", "pi"} {
		b := teamBox(RuntimeRunning, teamLabels(testTeamCurrent), func(c *agentbox.Config) { c.Agent = agent })
		if got := classifyPromptText(b, agentbox.PromptTextVersion); got.Status != PromptTextCurrent {
			t.Errorf("%s prompt text = %+v, want current", agent, got)
		}
	}
}

func TestObservePromptTextPriorityAndReasons(t *testing.T) {
	damage := &agentbox.PromptTextDamage{Box: "box", Space: "default"}
	other := errors.New("agentbox name is invalid")
	codex := errors.New("A mount covers /etc/codex/requirements.toml. Remove the mount or move its target.")
	programs := errors.New("This VM's copy of the box programs is damaged. Run yoloctl space recreate default.")
	for _, tc := range []struct {
		name          string
		box           Box
		damage, codex error
		programSet    error
		value, reason string
		status        PromptTextStatus
	}{
		{name: "healthy", box: teamBox(RuntimeRunning, teamLabels(testTeamCurrent), nil), value: "solo " + testTeamCurrent, status: PromptTextCurrent},
		{name: "damaged", box: teamBox(RuntimeRunning, teamLabels(testTeamCurrent), nil), damage: damage, codex: codex,
			value: "solo " + testTeamCurrent + " damaged", reason: damage.Error(), status: PromptTextDamaged},
		{name: "damaged different", box: teamBox(RuntimeStopped, teamLabels(testTeamOld), nil), damage: damage,
			value: "solo " + testTeamOld + " different damaged", reason: damage.Error(), status: PromptTextDamaged},
		{name: "damaged with damaged program set", box: teamBox(RuntimeRunning, teamLabels(testTeamCurrent), nil), damage: damage, programSet: programs,
			value: "solo " + testTeamCurrent + " damaged", reason: programs.Error(), status: PromptTextDamaged},
		{name: "unavailable different", box: teamBox(RuntimeRunning, teamLabels(testTeamOld), nil), codex: codex,
			value: "solo " + testTeamOld + " different unavailable", reason: codex.Error(), status: PromptTextUnavailable},
		// A shared pre-v1 bind: the private-copy check finds nothing, and
		// without a version there is no projection to call unavailable.
		{name: "shared legacy bind", box: teamBox(RuntimeRunning, teamLabels(""), nil), codex: codex,
			value: "legacy", status: PromptTextLegacy},
		// A private bind whose stamp is missing or malformed is damage the
		// label alone cannot show.
		{name: "unstamped private bind", box: teamBox(RuntimeRunning, teamLabels(""), nil), damage: damage,
			value: "solo damaged", reason: damage.Error(), status: PromptTextDamaged},
		{name: "unstamped private bind with damaged program set", box: teamBox(RuntimeRunning, teamLabels(""), nil), damage: damage, programSet: programs,
			value: "solo damaged", reason: programs.Error(), status: PromptTextDamaged},
		{name: "malformed stamp damaged", box: teamBox(RuntimeRunning, teamLabels("bad-stamp"), nil), damage: damage, codex: codex,
			value: "solo damaged", reason: damage.Error(), status: PromptTextDamaged},
		{name: "malformed stamp unobserved", box: teamBox(RuntimeRunning, teamLabels("bad-stamp"), nil), codex: codex,
			value: "? unknown", status: PromptTextUnknown},
		{name: "another error proves nothing", box: teamBox(RuntimeRunning, teamLabels(testTeamCurrent), nil), damage: other,
			value: "solo " + testTeamCurrent, status: PromptTextCurrent},
		{name: "no container observes nothing", box: teamBox(RuntimeMissing, "", nil), damage: damage, codex: codex,
			value: "solo not installed", status: PromptTextNotInstalled},
		{name: "unlisted container observes nothing", box: teamBox(RuntimeUnavailable, "", nil), damage: damage, codex: codex,
			value: "? unknown", status: PromptTextUnknown},
		{name: "outside v1 observes nothing", box: teamBox(RuntimeRunning, teamLabels(""), func(c *agentbox.Config) { c.Agent = "none" }), damage: damage,
			value: "—", status: PromptTextInapplicable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.box
			if tc.programSet != nil {
				b.programSetDamage = func() error { return tc.programSet }
			}
			b.PromptText = classifyPromptText(b, agentbox.PromptTextVersion)
			b.ObservePromptText(tc.damage, tc.codex)
			if got := b.PromptText; got.Value() != tc.value || got.Status != tc.status || got.Reason != tc.reason {
				t.Fatalf("prompt text = %+v (%q), want %q %s reason %q", got, got.Value(), tc.value, tc.status, tc.reason)
			}
		})
	}
}

func TestResolveSpacePromptTextFromListedLabelsOnly(t *testing.T) {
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
	r.PromptTextVersion = agentbox.PromptTextVersion
	r.InspectActual = func(context.Context, *agentbox.Config) (agentbox.ActualState, error) {
		t.Fatal("a summary read must not inspect containers")
		return agentbox.ActualState{}, nil
	}

	boxes, err := r.ResolveSpace(context.Background(), "default", RuntimeSummary)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]PromptText{
		"current": {Mode: "solo", Installed: testTeamCurrent, Current: testTeamCurrent, Status: PromptTextCurrent},
		"old":     {Mode: "solo", Installed: testTeamOld, Current: testTeamCurrent, Status: PromptTextDifferent},
		"legacy":  {Mode: "solo", Current: testTeamCurrent, Status: PromptTextLegacy},
		"fresh":   {Mode: "solo", Current: testTeamCurrent, Status: PromptTextNotInstalled},
	}
	for _, b := range boxes {
		if b.PromptText != want[b.Name] {
			t.Errorf("%s prompt text = %+v, want %+v", b.Name, b.PromptText, want[b.Name])
		}
	}

	// The drift and state a box shows do not depend on its prompt text.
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
			t.Errorf("%s: prompt text changed state %s/%s drift %s/%s reasons %v/%v", full[i].Name,
				full[i].State, plain[i].State, full[i].Drift, plain[i].Drift, full[i].Reasons, plain[i].Reasons)
		}
	}
}

func TestResolveSpacePromptTextUnknownWhileSpaceStopped(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveBox(t, "default", "coder")
	r := testResolver(nil)
	r.PromptTextVersion = agentbox.PromptTextVersion
	r.ListSpaces = func(context.Context) ([]vmhost.Instance, error) {
		return []vmhost.Instance{{Name: "default", Status: "Stopped"}}, nil
	}
	boxes, err := r.ResolveSpace(context.Background(), "default", RuntimeSummary)
	if err != nil {
		t.Fatal(err)
	}
	if got := boxes[0].PromptText; got.Status != PromptTextUnknown || got.Value() != "? unknown" {
		t.Fatalf("prompt text = %+v, want unknown", got)
	}

	// A failed container listing cannot inspect either.
	r = testResolver(nil)
	r.PromptTextVersion = agentbox.PromptTextVersion
	r.ListContainers = func(context.Context, string) ([]container.Container, error) {
		return nil, errors.New("nerdctl failed")
	}
	boxes, err = r.ResolveSpace(context.Background(), "default", RuntimeSummary)
	if err != nil {
		t.Fatal(err)
	}
	if got := boxes[0].PromptText; got.Status != PromptTextUnknown {
		t.Fatalf("prompt text after a failed listing = %+v, want unknown", got)
	}
}

func TestPromptTextJSONShape(t *testing.T) {
	data, err := json.Marshal(PromptText{Mode: "solo", Installed: testTeamOld, Current: testTeamCurrent, Status: PromptTextDamaged, Reason: "r"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), `{"mode":"solo","installed":"3451531ac8fe","current":"`+testTeamCurrent+`","status":"damaged","reason":"r"}`; got != want {
		t.Fatalf("prompt_text = %s, want %s", got, want)
	}
	data, _ = json.Marshal(PromptText{Status: PromptTextInapplicable})
	if got, want := string(data), `{"status":"inapplicable"}`; got != want {
		t.Fatalf("prompt_text = %s, want %s", got, want)
	}
}

func TestBoxDecodeWithoutPromptTextIsUnknown(t *testing.T) {
	// A controller built before prompt text serves no prompt_text.
	var old Box
	if err := json.Unmarshal([]byte(`{"space":"default","name":"box","state":"running"}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.PromptText != (PromptText{Status: PromptTextUnknown}) || old.Name != "box" || old.Space != "default" {
		t.Fatalf("decoded box = %+v", old)
	}
	want := PromptText{Mode: "solo", Installed: testTeamOld, Current: testTeamCurrent, Status: PromptTextDifferent}
	data, err := json.Marshal(Box{Space: "default", Name: "box", PromptText: want})
	if err != nil {
		t.Fatal(err)
	}
	var current Box
	if err := json.Unmarshal(data, &current); err != nil || current.PromptText != want {
		t.Fatalf("decoded prompt text = %+v (%v), want %+v", current.PromptText, err, want)
	}
}

func TestDifferentModeEvenWithTheSameHash(t *testing.T) {
	b := teamBox(RuntimeRunning, teamLabels(testTeamCurrent), func(c *agentbox.Config) { c.Features = []string{"yolo.team"} })
	if text := classifyPromptText(b, func(string) string { return testTeamCurrent }); text.Status != PromptTextDifferent || text.Mode != agentbox.ModeSolo {
		t.Fatalf("mode change hidden: %+v", text)
	}
}
