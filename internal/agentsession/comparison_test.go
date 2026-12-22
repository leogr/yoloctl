package agentsession

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession/observe"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

func TestComparisonUsesIndependentResolvedFields(t *testing.T) {
	at := time.Now()
	profile, err := agentprofile.Lookup("pi")
	if err != nil {
		t.Fatal(err)
	}
	table := &modelcatalog.Catalog{Version: "1", Models: map[string]modelcatalog.Model{
		"one/model": {ID: "one/model", Efforts: []string{"low", "high"}},
		"two/model": {ID: "two/model", Efforts: []string{"low", "high"}},
	}}
	previous := ReadSelectionCatalog
	t.Cleanup(func() { ReadSelectionCatalog = previous })
	ReadSelectionCatalog = func(_ context.Context, cfg *agentbox.Config, _ *agentprofile.Profile) SelectionCatalog {
		return SelectionCatalog{Table: table, Saved: table.Resolve("pi-ai", cfg.Model, cfg.Effort, "low", "high")}
	}
	cfg := &agentbox.Config{Agent: "pi", Model: "two/model", Effort: "high"}
	origin := table.Resolve("pi-ai", "one/model", "low")
	makeStatus := func(level, kind, live string) *Status {
		return &Status{Observed: &ObservedView{Health: string(observe.HealthOK), Live: live,
			Model:  &ObservedValueView{Value: "model", Provider: "one", At: at},
			Effort: &ObservedValueView{Value: level, Kind: kind, At: at}}}
	}
	cases := []struct {
		name, level, kind, read string
		live                    bool
		origin                  *modelcatalog.Resolution
		want                    []string
	}{
		{"saved provider differs", "low", "", "current", true, &origin, []string{ReasonModelDrift}},
		{"both differ", "high", "", "current", true, &origin, []string{ReasonModelDiffers, ReasonModelDrift}},
		{"default cannot prove effort", "default", observe.EffortDefault, "current", true, &origin, []string{ReasonModelDrift}},
		{"unmanaged cannot warn", "high", "", "current", true, nil, []string{ReasonModelDrift}},
		{"unreadable cannot compare", "high", "", "unavailable: read failed", true, &origin, nil},
		{"stopped historical", "high", "", "", false, &origin, []string{ReasonModelDiffers, ReasonModelDrift}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := makeStatus(c.level, c.kind, c.read)
			st.finishComparison(t.Context(), cfg, profile, c.origin, c.live)
			var codes []string
			for _, r := range st.Comparisons() {
				codes = append(codes, r.Code)
			}
			if !slices.Equal(codes, c.want) {
				t.Fatalf("reasons %v, want %v", codes, c.want)
			}
			if !c.live {
				for _, reason := range st.Comparisons() {
					if !strings.Contains(reason.Message, at.UTC().Format(time.RFC3339)) {
						t.Fatalf("historical comparison time: %q", reason.Message)
					}
				}
			}
		})
	}
	cfg.Model, cfg.Effort = "", "high"
	st := makeStatus("low", "", "current")
	st.finishComparison(t.Context(), cfg, profile, nil, true)
	if got := st.Comparisons(); len(got) != 1 || got[0].Code != ReasonModelDrift {
		t.Fatalf("effort-only comparison: %+v", got)
	}
}

// The saved settings and the report are compared by ID, whatever name is shown.
func TestComparisonIgnoresTheReportedModelName(t *testing.T) {
	profile, err := agentprofile.Lookup("claude")
	if err != nil {
		t.Fatal(err)
	}
	previous := ReadSelectionCatalog
	t.Cleanup(func() { ReadSelectionCatalog = previous })
	ReadSelectionCatalog = func(_ context.Context, cfg *agentbox.Config, _ *agentprofile.Profile) SelectionCatalog {
		return SelectionCatalog{Saved: modelcatalog.Resolution{Model: cfg.Model, Key: cfg.Model, Effort: cfg.Effort, Level: cfg.Effort}}
	}
	for model, want := range map[string]int{"claude-opus-5-6": 0, "claude-opus-5-5": 1} {
		st := &Status{Tracked: true, Observed: &ObservedView{Generation: 1, Health: string(observe.HealthOK), Live: "current",
			Model:  &ObservedValueView{Value: "claude-opus-5-6", Label: "Opus 5.6", Source: SourceStatusLine, At: time.Unix(1, 0)},
			Effort: &ObservedValueView{Value: "high", Source: SourceStatusLine, At: time.Unix(1, 0)}}}
		st.finishComparison(t.Context(), &agentbox.Config{Agent: "claude", Model: model, Effort: "high"}, profile, nil, true)
		if got := st.Comparisons(); len(got) != want {
			t.Errorf("saved %s: %+v, want %d", model, got, want)
		}
		if got := st.Observed.Model.ModelText(); got != "Opus 5.6" {
			t.Errorf("saved %s: shown %q", model, got)
		}
	}
}

// Only OpenCode compares a name its list lacks. For the others it may be a
// short name such as sonnet, which says nothing about the reported ID.
func TestComparisonNeedsAKeyOutsideOpenCode(t *testing.T) {
	previous := ReadSelectionCatalog
	t.Cleanup(func() { ReadSelectionCatalog = previous })
	table := &modelcatalog.Catalog{Version: "1.2.3", Models: map[string]modelcatalog.Model{"listed": {ID: "listed"}}}
	ReadSelectionCatalog = func(_ context.Context, cfg *agentbox.Config, _ *agentprofile.Profile) SelectionCatalog {
		return SelectionCatalog{Table: table, Saved: table.Resolve("list", cfg.Model, "")}
	}
	for _, tc := range []struct{ agent, saved, provider, reported string }{
		{"claude", "sonnet", "", "claude-sonnet-5-6"},
		{"codex", "sol", "", "gpt-6.2-sol"},
		{"pi", "openai/sol", "openai", "gpt-6.2-sol"},
	} {
		profile, err := agentprofile.Lookup(tc.agent)
		if err != nil {
			t.Fatal(err)
		}
		origin, at := table.Resolve("list", tc.saved, ""), time.Unix(1, 0)
		st := &Status{Observed: &ObservedView{Health: string(observe.HealthOK), Live: "current",
			Model:  &ObservedValueView{Value: tc.reported, Provider: tc.provider, At: at},
			Effort: &ObservedValueView{Value: "high", At: at}}}
		st.finishComparison(t.Context(), &agentbox.Config{Agent: tc.agent, Model: tc.saved}, profile, &origin, true)
		if got := st.Comparisons(); len(got) != 0 {
			t.Errorf("%s, saved %s: %+v", tc.agent, tc.saved, got)
		}
	}
}

// Only a current report with a conversation may ask for a missing agy list.
func TestComparisonNamesAConversationReport(t *testing.T) {
	profile, err := agentprofile.Lookup("agy")
	if err != nil {
		t.Fatal(err)
	}
	previous := ReadSelectionCatalog
	t.Cleanup(func() { ReadSelectionCatalog = previous })
	var reported bool
	ReadSelectionCatalog = func(ctx context.Context, _ *agentbox.Config, _ *agentprofile.Profile) SelectionCatalog {
		reported = ConversationReported(ctx)
		return SelectionCatalog{}
	}
	for _, tc := range []struct {
		id         string
		live, want bool
	}{{"", true, false}, {"9d427503-c008-4f72-82e3-8f77203d5afb", true, true}, {"9d427503-c008-4f72-82e3-8f77203d5afb", false, false}} {
		at := time.Unix(1, 0)
		st := &Status{Observed: &ObservedView{ID: tc.id, Health: string(observe.HealthOK), Live: "current",
			Model: &ObservedValueView{Value: "Gemini Carbon (Medium)", At: at}, Effort: &ObservedValueView{Value: "medium", At: at}}}
		st.finishComparison(t.Context(), &agentbox.Config{Agent: "agy"}, profile, nil, tc.live)
		if reported != tc.want {
			t.Errorf("conversation %q, live=%t: %t", tc.id, tc.live, reported)
		}
	}
}

func TestReportLinesKeepLastTurnProvider(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	for _, provider := range []string{"one", "two"} {
		o := &ObservedView{Model: &ObservedValueView{Value: "picker", Provider: "selection", At: at},
			Effort: &ObservedValueView{Value: "high", At: at}, LastTurn: &ObservedValueView{Value: "M", Provider: provider, At: at}}
		for _, live := range []bool{false, true} {
			text := strings.Join(o.ReportLines(live), "\n")
			if !strings.Contains(text, "Model: selection/picker · Effort: high") || !strings.Contains(text, "Last reported turn "+provider+"/M") {
				t.Fatalf("selection and turn (%t): %s", live, text)
			}
		}
	}
}

func TestReportSelectionAndListAttribution(t *testing.T) {
	o := &ObservedView{Model: &ObservedValueView{Value: "model-x"}, Effort: &ObservedValueView{Value: "high", Kind: effortList, ListSource: "agy account catalog", ListVersion: "1.2.3"}}
	for _, live := range []bool{false, true} {
		lines := strings.Join(o.ReportLines(live), "\n")
		if strings.Contains(lines, "Reported selection") != live || strings.Count(lines, "Catalog: agy account catalog · Version: 1.2.3") != 1 || !strings.Contains(lines, "Model: model-x · Effort: high") {
			t.Errorf("live=%t: %s", live, lines)
		}
	}
	o.Effort = &ObservedValueView{Value: "high"}
	if got := strings.Join(o.ReportLines(true), "\n"); strings.Contains(got, "Catalog:") {
		t.Fatalf("native effort: %s", got)
	}
	o.Effort = nil
	if got := strings.Join(o.ReportLines(true), "\n"); strings.Contains(got, "Reported selection") {
		t.Fatalf("incomplete: %s", got)
	}
}
