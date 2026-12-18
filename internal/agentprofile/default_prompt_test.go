package agentprofile

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/boxskills"
)

func TestDefaultPromptPreservesProfileJSON(t *testing.T) {
	const key = "OPENCODE_CONFIG_CONTENT"
	const original = `{"instructions":["person.md"],"share":"disabled"}`
	p := &Profile{
		RequiredEnv:   map[string]string{key: original, "OTHER": "keep"},
		DefaultPrompt: &DefaultPromptSpec{JSONEnv: key, JSONListKey: "instructions"},
	}
	got, err := p.WithDefaultPrompt("box-one")
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Instructions []string
		Share        string
	}
	if err := json.Unmarshal([]byte(got.RequiredEnv[key]), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Share != "disabled" || !slices.Equal(settings.Instructions, []string{"person.md", boxskills.PromptFile("box-one")}) {
		t.Fatalf("unexpected settings %+v", settings)
	}
	if p.RequiredEnv[key] != original || got.RequiredEnv["OTHER"] != "keep" {
		t.Fatal("profile launch settings changed")
	}
}

func TestDefaultPromptEnvironmentIsLaunchLocal(t *testing.T) {
	const key = "CUSTOM_INSTRUCTIONS"
	for _, original := range []map[string]string{nil, {key: "old", "OTHER": "keep"}} {
		p := &Profile{DefaultPrompt: &DefaultPromptSpec{Env: key}, RequiredEnv: original}
		first, err := p.WithDefaultPrompt("box-one")
		if err != nil {
			t.Fatal(err)
		}
		second, err := p.WithDefaultPrompt("box-two")
		if err != nil {
			t.Fatal(err)
		}
		if first.RequiredEnv[key] != boxskills.PromptFile("box-one") ||
			second.RequiredEnv[key] != boxskills.PromptFile("box-two") ||
			p.RequiredEnv[key] == first.RequiredEnv[key] || second.RequiredEnv["OTHER"] != original["OTHER"] {
			t.Fatal("launch settings leaked across profile expansions")
		}
	}
}

func TestDefaultPromptRejectsMixedAndInvalidEnvironmentRoutes(t *testing.T) {
	for _, spec := range []DefaultPromptSpec{
		{Env: "INVALID=KEY"},
		{Env: "KEY", Args: []string{"{{prompt_file}}"}},
		{Env: "KEY", JSONEnv: "JSON", JSONListKey: "instructions"},
	} {
		if _, err := (&Profile{DefaultPrompt: &spec}).WithDefaultPrompt("box-one"); err == nil {
			t.Errorf("accepted %+v", spec)
		}
	}
}

func TestAdapterAndDefaultPromptHaveOneRoute(t *testing.T) {
	for _, name := range []string{"codex", "pi"} {
		profile, err := Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		p := *profile
		if p.DefaultPrompt != nil {
			t.Fatalf("%s declares two routes", name)
		}
		p.DefaultPrompt = &DefaultPromptSpec{Env: "YOLOCTL_PROMPT_FILE"}
		if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "remove default_prompt") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
