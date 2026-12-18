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

var (
	promptTextCurrentTest = agentbox.PromptTextVersion(agentbox.ModeSolo)
	promptTextOldTest     = "3451531ac8fe"
)

func promptTextViewBox(name string, t boxstate.PromptText) boxstate.Box {
	return boxstate.Box{
		Space: "dev", Name: name, State: boxstate.DisplayRunning,
		Declaration: boxstate.DeclarationDeclared, Runtime: boxstate.RuntimeRunning,
		Session: boxstate.SessionInfo{State: boxstate.SessionRunning}, Drift: boxstate.DriftInSync,
		Config:     &agentbox.Config{Name: name, Space: "dev", Agent: "claude", Image: "img"},
		PromptText: t,
	}
}

func mixedPromptTextBoxes() []boxstate.Box {
	return []boxstate.Box{
		promptTextViewBox("current", boxstate.PromptText{Mode: "solo", Installed: promptTextCurrentTest, Current: promptTextCurrentTest, Status: boxstate.PromptTextCurrent}),
		promptTextViewBox("old", boxstate.PromptText{Mode: "solo", Installed: promptTextOldTest, Current: promptTextCurrentTest, Status: boxstate.PromptTextDifferent}),
		promptTextViewBox("retained", boxstate.PromptText{Mode: "solo", Current: promptTextCurrentTest, Status: boxstate.PromptTextLegacy}),
		promptTextViewBox("shell", boxstate.PromptText{Status: boxstate.PromptTextInapplicable}),
	}
}

func TestBoxListPromptTextColumnBeforeReasonInBothLayouts(t *testing.T) {
	for _, allSpaces := range []bool{false, true} {
		var buf bytes.Buffer
		if err := printBoxStates(&buf, mixedPromptTextBoxes(), allSpaces); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
		header := strings.Fields(lines[0])
		want := []string{"NAME", "STATE", "AGENT", "WORKDIR", "SESSION", "IMAGE", "PROMPT", "REASON"}
		if allSpaces {
			want = append([]string{"SPACE"}, want...)
		}
		if strings.Join(header, " ") != strings.Join(want, " ") {
			t.Fatalf("all-spaces=%v header = %q, want %q", allSpaces, lines[0], want)
		}
		column := strings.Index(lines[0], "PROMPT")
		for i, value := range []string{"solo " + promptTextCurrentTest, "solo " + promptTextOldTest + " different", "legacy", "—"} {
			if got := lines[i+1][column:]; !strings.HasPrefix(got, value) {
				t.Errorf("all-spaces=%v row %d PROMPT = %q, want %q", allSpaces, i, got, value)
			}
		}
	}
}

func TestBoxListJSONPromptTextSurvivesAllSpacesAggregation(t *testing.T) {
	boxes := mixedPromptTextBoxes()
	// Each controller serves its boxes with the prompt text it resolved against
	// its own embedded version; the host aggregation decodes them unchanged.
	data, err := json.Marshal([]controllerBoxView{{State: boxes[1]}})
	if err != nil {
		t.Fatal(err)
	}
	var views []controllerBoxView
	if err := json.Unmarshal(data, &views); err != nil {
		t.Fatal(err)
	}
	if views[0].State.PromptText != boxes[1].PromptText {
		t.Fatalf("aggregated prompt text = %+v, want %+v", views[0].State.PromptText, boxes[1].PromptText)
	}

	var buf bytes.Buffer
	if err := writeBoxStatesJSON(&buf, boxes); err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Name       string                     `json:"name"`
		PromptText map[string]json.RawMessage `json:"prompt_text"`
	}
	if bytes.Contains(buf.Bytes(), []byte(`"team_text"`)) || bytes.Contains(buf.Bytes(), []byte(`"outdated"`)) {
		t.Fatal("obsolete prompt view")
	}
	if err := json.Unmarshal(buf.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"current":  `{"current":"` + promptTextCurrentTest + `","installed":"` + promptTextCurrentTest + `","mode":"solo","status":"current"}`,
		"old":      `{"current":"` + promptTextCurrentTest + `","installed":"3451531ac8fe","mode":"solo","status":"different"}`,
		"retained": `{"current":"` + promptTextCurrentTest + `","mode":"solo","status":"legacy"}`,
		"shell":    `{"status":"inapplicable"}`,
	}
	for _, row := range rows {
		got, _ := json.Marshal(row.PromptText)
		if string(got) != want[row.Name] {
			t.Errorf("%s prompt_text = %s, want %s", row.Name, got, want[row.Name])
		}
	}
}

func damagedPromptText() boxstate.PromptText {
	return boxstate.PromptText{
		Mode: "solo", Installed: promptTextCurrentTest, Current: promptTextCurrentTest, Status: boxstate.PromptTextDamaged,
		Reason: "The startup instructions in coder are damaged. Save files kept only in the container before running yoloctl box recreate coder --space dev.",
	}
}

func TestBoxShowPromptTextLineAndExplanation(t *testing.T) {
	d := &container.Details{Name: "coder", Image: "img", Status: "Up", Running: true,
		Labels: map[string]string{agentbox.LabelSpace: "dev", agentbox.LabelPromptText: promptTextCurrentTest}}
	resolved := promptTextViewBox("coder", damagedPromptText())
	var buf bytes.Buffer
	if err := writeAgentboxShow(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, &resolved); err != nil {
		t.Fatal(err)
	}
	want := "Prompt: solo " + promptTextCurrentTest + " damaged\n        " + damagedPromptText().Reason + "\n"
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("full show lacks %q:\n%s", want, buf.String())
	}

	buf.Reset()
	if err := writeAgentboxShowJSON(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, &resolved); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		PromptText boxstate.PromptText `json:"prompt_text"`
	}
	if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.PromptText != damagedPromptText() {
		t.Fatalf("show JSON prompt_text = %+v, want %+v", doc.PromptText, damagedPromptText())
	}

	// A healthy value has no explanation line.
	healthy := promptTextViewBox("coder", boxstate.PromptText{Mode: "solo", Installed: promptTextOldTest, Current: promptTextCurrentTest, Status: boxstate.PromptTextDifferent})
	buf.Reset()
	if err := writeAgentboxShow(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, &healthy); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Prompt: solo 3451531ac8fe different\nCreated") && !strings.Contains(buf.String(), "Prompt: solo 3451531ac8fe different\nMounts") {
		t.Fatalf("different show line wrong or followed by an explanation:\n%s", buf.String())
	}
}

func TestBoxShowCompactPromptText(t *testing.T) {
	for _, tc := range []struct {
		runtime boxstate.RuntimeState
		text    boxstate.PromptText
		want    string
	}{
		{boxstate.RuntimeMissing, boxstate.PromptText{Mode: "solo", Current: promptTextCurrentTest, Status: boxstate.PromptTextNotInstalled}, "Prompt:      solo not installed\n"},
		{boxstate.RuntimeUnavailable, boxstate.PromptText{Status: boxstate.PromptTextUnknown}, "Prompt:      ? unknown\n"},
	} {
		b := promptTextViewBox("coder", tc.text)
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
			PromptText boxstate.PromptText `json:"prompt_text"`
		}
		if err := json.Unmarshal(buf.Bytes(), &doc); err != nil || doc.PromptText != tc.text {
			t.Errorf("compact show JSON prompt_text = %+v (%v), want %+v", doc.PromptText, err, tc.text)
		}
	}
}

// listedPromptTextBox is a resolved box whose container the list saw, with the
// prompt text the label alone gave it.
func listedPromptTextBox(t boxstate.PromptText) boxstate.Box {
	b := promptTextViewBox("coder", t)
	b.Container = &container.Container{Name: "coder"}
	return b
}

func stubPromptTextObservers(t *testing.T, damage, codex error) *int {
	t.Helper()
	oldText, oldCodex := observePromptTextFn, observeCodexTeamFn
	t.Cleanup(func() { observePromptTextFn, observeCodexTeamFn = oldText, oldCodex })
	codexCalls := 0
	observePromptTextFn = func(*agentbox.Config, *container.Details) error { return damage }
	observeCodexTeamFn = func(*agentbox.Config, *container.Details) error {
		codexCalls++
		return codex
	}
	return &codexCalls
}

func TestBoxShowObservesPrivateCopyWithOrWithoutVersion(t *testing.T) {
	damage := &agentbox.PromptTextDamage{Box: "coder", Space: "dev"}
	codex := errors.New("A mount covers /etc/codex/requirements.toml. Remove the mount or move its target.")
	legacy := boxstate.PromptText{Mode: "solo", Current: promptTextCurrentTest, Status: boxstate.PromptTextLegacy}
	malformed := boxstate.PromptText{Mode: "solo", Current: promptTextCurrentTest, Status: boxstate.PromptTextUnknown}
	current := boxstate.PromptText{Mode: "solo", Installed: promptTextCurrentTest, Current: promptTextCurrentTest, Status: boxstate.PromptTextCurrent}
	for _, tc := range []struct {
		name       string
		listed     boxstate.PromptText
		label      string
		damage     error
		codex      error
		codexCalls int
		line       string
		reason     string
		json       string
	}{
		{name: "unstamped private bind", listed: legacy, damage: damage, codex: codex,
			line: "solo damaged", reason: damage.Error(),
			json: `{"current":"` + promptTextCurrentTest + `","mode":"solo","reason":"` + damage.Error() + `","status":"damaged"}`},
		{name: "malformed stamp", listed: malformed, label: "bad-stamp", damage: damage, codex: codex,
			line: "solo damaged", reason: damage.Error(),
			json: `{"current":"` + promptTextCurrentTest + `","mode":"solo","reason":"` + damage.Error() + `","status":"damaged"}`},
		{name: "shared pre-v1 bind", listed: legacy, codex: codex,
			line: "legacy",
			json: `{"current":"` + promptTextCurrentTest + `","mode":"solo","status":"legacy"}`},
		{name: "installed version with projection problem", listed: current, label: promptTextCurrentTest, codex: codex, codexCalls: 1,
			line: "solo " + promptTextCurrentTest + " unavailable", reason: codex.Error(),
			json: `{"current":"` + promptTextCurrentTest + `","installed":"` + promptTextCurrentTest + `","mode":"solo","reason":"` + codex.Error() + `","status":"unavailable"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := stubPromptTextObservers(t, tc.damage, tc.codex)
			labels := map[string]string{agentbox.LabelSpace: "dev"}
			if tc.label != "" {
				labels[agentbox.LabelPromptText] = tc.label
			}
			d := &container.Details{Name: "coder", Image: "img", Status: "Up", Running: true, Labels: labels}
			resolved := listedPromptTextBox(tc.listed)
			observeShowPromptText(&resolved, d)
			if *calls != tc.codexCalls {
				t.Fatalf("Codex projection checked %d times, want %d", *calls, tc.codexCalls)
			}

			var buf bytes.Buffer
			if err := writeAgentboxShow(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, &resolved); err != nil {
				t.Fatal(err)
			}
			want := "Prompt: " + tc.line + "\n"
			if tc.reason != "" {
				want += "        " + tc.reason + "\n"
			}
			if !strings.Contains(buf.String(), want) {
				t.Fatalf("full show lacks %q:\n%s", want, buf.String())
			}
			// The raw Labels list keeps every label; the prompt text value never
			// carries a malformed stamp.
			if strings.Contains(buf.String(), "Prompt: bad-stamp") {
				t.Fatalf("full show gives the malformed stamp as the prompt text:\n%s", buf.String())
			}

			buf.Reset()
			if err := writeAgentboxShowJSON(&buf, d, "dev", landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{State: "running"}, &resolved); err != nil {
				t.Fatal(err)
			}
			var doc struct {
				PromptText map[string]string `json:"prompt_text"`
			}
			if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
				t.Fatal(err)
			}
			if got, _ := json.Marshal(doc.PromptText); string(got) != tc.json {
				t.Fatalf("show JSON prompt_text = %s, want %s", got, tc.json)
			}
		})
	}
}

func TestBoxListAllSpacesRowWithoutPromptTextIsUnknown(t *testing.T) {
	// A controller built before prompt text serves rows without prompt_text.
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
		PromptText map[string]string `json:"prompt_text"`
	}
	if bytes.Contains(buf.Bytes(), []byte(`"team_text"`)) || bytes.Contains(buf.Bytes(), []byte(`"outdated"`)) {
		t.Fatal("obsolete prompt view")
	}
	if err := json.Unmarshal(buf.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(rows[0].PromptText); string(got) != `{"status":"unknown"}` {
		t.Fatalf("all-spaces JSON prompt_text = %s, want unknown", got)
	}
	buf.Reset()
	if err := printBoxStates(&buf, boxes, true); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if got := lines[1][strings.Index(lines[0], "PROMPT"):]; !strings.HasPrefix(got, "? unknown") {
		t.Fatalf("all-spaces PROMPT = %q, want ? unknown", got)
	}
}

func TestCreateWarnsMissingPromptOnlyOutsidePromptText(t *testing.T) {
	for _, tc := range []struct {
		name string
		team bool
		warn bool
	}{
		{"pi with prompt text", false, false},
		{"pi with team", true, false},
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
			if tc.team {
				cfg.Features = append(cfg.Features, "yolo.team")
			}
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
