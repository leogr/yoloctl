package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
)

const (
	teamTextCurrentTest = "c2a24db43ec1"
	teamTextOldTest     = "3451531ac8fe"
)

func teamTextViewBox(name string, t boxstate.TeamText) boxstate.Box {
	return boxstate.Box{
		Space: "dev", Name: name, State: boxstate.DisplayRunning,
		Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeRunning,
		Session: boxstate.SessionInfo{State: boxstate.SessionRunning}, Drift: boxstate.DriftInSync,
		Config:   &agentbox.Config{Name: name, Space: "dev", Agent: "claude", Image: "img"},
		TeamText: t,
	}
}

func mixedTeamTextBoxes() []boxstate.Box {
	return []boxstate.Box{
		teamTextViewBox("current", boxstate.TeamText{Installed: teamTextCurrentTest, Current: teamTextCurrentTest, Status: boxstate.TeamTextCurrent}),
		teamTextViewBox("old", boxstate.TeamText{Installed: teamTextOldTest, Current: teamTextCurrentTest, Status: boxstate.TeamTextOutdated}),
		teamTextViewBox("retained", boxstate.TeamText{Current: teamTextCurrentTest, Status: boxstate.TeamTextLegacy}),
		teamTextViewBox("quiet", boxstate.TeamText{Installed: teamTextCurrentTest, Current: teamTextCurrentTest, Status: boxstate.TeamTextDisabled}),
		teamTextViewBox("shell", boxstate.TeamText{Status: boxstate.TeamTextInapplicable}),
	}
}

func TestBoxListTeamTextColumnBeforeReasonInBothLayouts(t *testing.T) {
	for _, allSpaces := range []bool{false, true} {
		var buf bytes.Buffer
		if err := printBoxStates(&buf, mixedTeamTextBoxes(), allSpaces); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
		header := strings.Fields(lines[0])
		want := []string{"NAME", "STATE", "AGENT", "WORKDIR", "SESSION", "IMAGE", "TEAM", "TEXT", "REASON"}
		if allSpaces {
			want = append([]string{"SPACE"}, want...)
		}
		if strings.Join(header, " ") != strings.Join(want, " ") {
			t.Fatalf("all-spaces=%v header = %q, want %q", allSpaces, lines[0], want)
		}
		column := strings.Index(lines[0], "TEAM TEXT")
		for i, value := range []string{teamTextCurrentTest, teamTextOldTest + " outdated", "legacy outdated", teamTextCurrentTest + " disabled", "—"} {
			if got := lines[i+1][column:]; !strings.HasPrefix(got, value) {
				t.Errorf("all-spaces=%v row %d TEAM TEXT = %q, want %q", allSpaces, i, got, value)
			}
		}
	}
}

func TestBoxListJSONTeamTextSurvivesAllSpacesAggregation(t *testing.T) {
	boxes := mixedTeamTextBoxes()
	// Each controller serves its boxes with the team text it resolved against
	// its own embedded version; the host aggregation decodes them unchanged.
	data, err := json.Marshal([]controllerBoxView{{State: boxes[1]}})
	if err != nil {
		t.Fatal(err)
	}
	var views []controllerBoxView
	if err := json.Unmarshal(data, &views); err != nil {
		t.Fatal(err)
	}
	if views[0].State.TeamText != boxes[1].TeamText {
		t.Fatalf("aggregated team text = %+v, want %+v", views[0].State.TeamText, boxes[1].TeamText)
	}

	var buf bytes.Buffer
	if err := writeBoxStatesJSON(&buf, boxes); err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Name     string                     `json:"name"`
		TeamText map[string]json.RawMessage `json:"team_text"`
	}
	if err := json.Unmarshal(buf.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"current":  `{"current":"c2a24db43ec1","installed":"c2a24db43ec1","status":"current"}`,
		"old":      `{"current":"c2a24db43ec1","installed":"3451531ac8fe","status":"outdated"}`,
		"retained": `{"current":"c2a24db43ec1","status":"legacy"}`,
		"quiet":    `{"current":"c2a24db43ec1","installed":"c2a24db43ec1","status":"disabled"}`,
		"shell":    `{"status":"inapplicable"}`,
	}
	for _, row := range rows {
		got, _ := json.Marshal(row.TeamText)
		if string(got) != want[row.Name] {
			t.Errorf("%s team_text = %s, want %s", row.Name, got, want[row.Name])
		}
	}
}

func damagedTeamText() boxstate.TeamText {
	return boxstate.TeamText{
		Installed: teamTextCurrentTest, Current: teamTextCurrentTest, Status: boxstate.TeamTextDamaged,
		Reason: "The team instructions in coder are damaged. Save files kept only in the container before running yoloctl box recreate coder --space dev.",
	}
}

func TestBoxShowTeamTextLineAndExplanation(t *testing.T) {
	d := &container.Details{Name: "coder", Image: "img", Status: "Up", Running: true,
		Labels: map[string]string{agentbox.LabelSpace: "dev", agentbox.LabelTeamText: teamTextCurrentTest}}
	resolved := teamTextViewBox("coder", damagedTeamText())
	var buf bytes.Buffer
	if err := writeAgentboxShow(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, &resolved); err != nil {
		t.Fatal(err)
	}
	want := "Team text: c2a24db43ec1 damaged\n           " + damagedTeamText().Reason + "\n"
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("full show lacks %q:\n%s", want, buf.String())
	}

	buf.Reset()
	if err := writeAgentboxShowJSON(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, &resolved); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		TeamText boxstate.TeamText `json:"team_text"`
	}
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.TeamText != damagedTeamText() {
		t.Fatalf("show JSON team_text = %+v, want %+v", doc.TeamText, damagedTeamText())
	}

	// A healthy value has no explanation line.
	healthy := teamTextViewBox("coder", boxstate.TeamText{Installed: teamTextOldTest, Current: teamTextCurrentTest, Status: boxstate.TeamTextOutdated})
	buf.Reset()
	if err := writeAgentboxShow(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, &healthy); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Team text: 3451531ac8fe outdated\nCreated") && !strings.Contains(buf.String(), "Team text: 3451531ac8fe outdated\nMounts") {
		t.Fatalf("outdated show line wrong or followed by an explanation:\n%s", buf.String())
	}
}

func TestBoxShowCompactTeamText(t *testing.T) {
	for _, tc := range []struct {
		runtime boxstate.RuntimeState
		text    boxstate.TeamText
		want    string
	}{
		{boxstate.RuntimeMissing, boxstate.TeamText{Current: teamTextCurrentTest, Status: boxstate.TeamTextNotInstalled}, "Team text:   not installed\n"},
		{boxstate.RuntimeUnavailable, boxstate.TeamText{Status: boxstate.TeamTextUnknown}, "Team text:   ? unknown\n"},
	} {
		b := teamTextViewBox("coder", tc.text)
		b.Runtime = tc.runtime
		var buf bytes.Buffer
		if err := writeBoxStateSummary(&buf, b); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(buf.String(), "Drift:       in_sync\n"+tc.want) {
			t.Errorf("compact show lacks %q after Drift:\n%s", tc.want, buf.String())
		}
		buf.Reset()
		if err := writeBoxStateJSON(&buf, b); err != nil {
			t.Fatal(err)
		}
		var doc struct {
			TeamText boxstate.TeamText `json:"team_text"`
		}
		if err := json.Unmarshal(buf.Bytes(), &doc); err != nil || doc.TeamText != tc.text {
			t.Errorf("compact show JSON team_text = %+v (%v), want %+v", doc.TeamText, err, tc.text)
		}
	}
}

// listedTeamTextBox is a resolved box whose container the list saw, with the
// team text the label alone gave it.
func listedTeamTextBox(t boxstate.TeamText, noDefaultPrompt bool) boxstate.Box {
	b := teamTextViewBox("coder", t)
	b.Config.NoDefaultPrompt = noDefaultPrompt
	b.Container = &container.Container{Name: "coder"}
	return b
}

func stubTeamTextObservers(t *testing.T, damage, codex error) *int {
	t.Helper()
	oldText, oldCodex := observeTeamTextFn, observeCodexTeamFn
	t.Cleanup(func() { observeTeamTextFn, observeCodexTeamFn = oldText, oldCodex })
	codexCalls := 0
	observeTeamTextFn = func(*agentbox.Config, *container.Details) error { return damage }
	observeCodexTeamFn = func(*agentbox.Config, *container.Details) error {
		codexCalls++
		return codex
	}
	return &codexCalls
}

func TestBoxShowObservesPrivateCopyWithOrWithoutVersion(t *testing.T) {
	damage := &agentbox.TeamTextDamage{Box: "coder", Space: "dev"}
	codex := errors.New("A mount covers /etc/codex/requirements.toml. To keep your mount, set --no-default-prompt.")
	legacy := boxstate.TeamText{Current: teamTextCurrentTest, Status: boxstate.TeamTextLegacy}
	optedOut := boxstate.TeamText{Current: teamTextCurrentTest, Status: boxstate.TeamTextDisabled}
	malformed := boxstate.TeamText{Current: teamTextCurrentTest, Status: boxstate.TeamTextUnknown}
	current := boxstate.TeamText{Installed: teamTextCurrentTest, Current: teamTextCurrentTest, Status: boxstate.TeamTextCurrent}
	for _, tc := range []struct {
		name       string
		listed     boxstate.TeamText
		optOut     bool
		label      string
		damage     error
		codex      error
		codexCalls int
		line       string
		reason     string
		json       string
	}{
		{name: "unstamped private bind", listed: legacy, damage: damage, codex: codex,
			line: "damaged", reason: damage.Error(),
			json: `{"current":"c2a24db43ec1","reason":"` + damage.Error() + `","status":"damaged"}`},
		{name: "unstamped private bind opted out", listed: optedOut, optOut: true, damage: damage,
			line: "damaged", reason: damage.Error(),
			json: `{"current":"c2a24db43ec1","reason":"` + damage.Error() + `","status":"damaged"}`},
		{name: "malformed stamp", listed: malformed, label: "bad-stamp", damage: damage, codex: codex,
			line: "damaged", reason: damage.Error(),
			json: `{"current":"c2a24db43ec1","reason":"` + damage.Error() + `","status":"damaged"}`},
		{name: "shared pre-v1 bind", listed: legacy, codex: codex,
			line: "legacy outdated",
			json: `{"current":"c2a24db43ec1","status":"legacy"}`},
		{name: "shared pre-v1 bind opted out", listed: optedOut, optOut: true,
			line: "disabled",
			json: `{"current":"c2a24db43ec1","status":"disabled"}`},
		{name: "installed version with projection problem", listed: current, label: teamTextCurrentTest, codex: codex, codexCalls: 1,
			line: teamTextCurrentTest + " unavailable", reason: codex.Error(),
			json: `{"current":"c2a24db43ec1","installed":"c2a24db43ec1","reason":"` + codex.Error() + `","status":"unavailable"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := stubTeamTextObservers(t, tc.damage, tc.codex)
			labels := map[string]string{agentbox.LabelSpace: "dev"}
			if tc.label != "" {
				labels[agentbox.LabelTeamText] = tc.label
			}
			d := &container.Details{Name: "coder", Image: "img", Status: "Up", Running: true, Labels: labels}
			resolved := listedTeamTextBox(tc.listed, tc.optOut)
			observeShowTeamText(&resolved, d)
			if *calls != tc.codexCalls {
				t.Fatalf("Codex projection checked %d times, want %d", *calls, tc.codexCalls)
			}

			var buf bytes.Buffer
			if err := writeAgentboxShow(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, &resolved); err != nil {
				t.Fatal(err)
			}
			want := "Team text: " + tc.line + "\n"
			if tc.reason != "" {
				want += "           " + tc.reason + "\n"
			}
			if !strings.Contains(buf.String(), want) {
				t.Fatalf("full show lacks %q:\n%s", want, buf.String())
			}
			// The raw Labels list keeps every label; the team text value never
			// carries a malformed stamp.
			if strings.Contains(buf.String(), "Team text: bad-stamp") {
				t.Fatalf("full show gives the malformed stamp as the team text:\n%s", buf.String())
			}

			buf.Reset()
			if err := writeAgentboxShowJSON(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, &resolved); err != nil {
				t.Fatal(err)
			}
			var doc struct {
				TeamText map[string]string `json:"team_text"`
			}
			if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
				t.Fatal(err)
			}
			if got, _ := json.Marshal(doc.TeamText); string(got) != tc.json {
				t.Fatalf("show JSON team_text = %s, want %s", got, tc.json)
			}
		})
	}
}

func TestBoxListAllSpacesRowWithoutTeamTextIsUnknown(t *testing.T) {
	// A controller built before team text serves rows without team_text.
	data := []byte(`[{"state":{"space":"old","name":"coder","state":"running","declaration":"declared","runtime":"running","drift":"in_sync"}}]`)
	var views []controllerBoxView
	if err := json.Unmarshal(data, &views); err != nil {
		t.Fatal(err)
	}
	boxes := []boxstate.Box{views[0].State}
	var buf bytes.Buffer
	if err := writeBoxStatesJSON(&buf, boxes); err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		TeamText map[string]string `json:"team_text"`
	}
	if err := json.Unmarshal(buf.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(rows[0].TeamText); string(got) != `{"status":"unknown"}` {
		t.Fatalf("all-spaces JSON team_text = %s, want unknown", got)
	}
	buf.Reset()
	if err := printBoxStates(&buf, boxes, true); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if got := lines[1][strings.Index(lines[0], "TEAM TEXT"):]; !strings.HasPrefix(got, "? unknown") {
		t.Fatalf("all-spaces TEAM TEXT = %q, want ? unknown", got)
	}
}

func TestCreateWarnsMissingPromptOnlyOutsideTeamText(t *testing.T) {
	for _, tc := range []struct {
		name        string
		noTeamSkill bool
		warn        bool
	}{
		{"pi with team text", false, false},
		{"pi without team skill", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			if err := account.New("default", "personal").Save(); err != nil {
				t.Fatal(err)
			}
			opts := agentboxCreateOptions{Space: "default", Name: "pi", Agent: "pi", Account: "personal", Image: "img:1", Features: []string{"pi"}}
			opts.workdir = agentbox.NewEphemeralWorkdir(opts.Name)
			cfg, _, err := buildAgentboxConfig(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}
			cfg.NoTeamSkill = tc.noTeamSkill
			wire, _ := captureCLIRecords(t)
			if err := persistBoxManifestWithAccount(cfg); err != nil {
				t.Fatal(err)
			}
			warned := false
			for _, r := range readCLIRecords(t, wire) {
				if r.Level == slog.LevelWarn && strings.Contains(r.Message, "has no default prompt route") {
					warned = true
				}
			}
			if warned != tc.warn {
				t.Fatalf("missing-prompt warning = %v, want %v", warned, tc.warn)
			}
		})
	}
}
