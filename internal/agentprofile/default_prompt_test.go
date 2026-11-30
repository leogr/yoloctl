package agentprofile

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/leogr/yoloctl/internal/boxskills"
)

func TestDefaultPromptPreservesProfileJSON(t *testing.T) {
	const key = "OPENCODE_CONFIG_CONTENT"
	const original = `{"instructions":["person.md"],"share":"disabled"}`
	p := &Profile{
		LaunchEnv:     map[string]string{key: original, "OTHER": "keep"},
		DefaultPrompt: &DefaultPromptSpec{JSONEnv: key, JSONListKey: "instructions"},
	}
	got, err := p.WithDefaultPrompt()
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Instructions []string
		Share        string
	}
	if err := json.Unmarshal([]byte(got.LaunchEnv[key]), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.Share != "disabled" || !slices.Equal(settings.Instructions, []string{"person.md", boxskills.PromptFile}) {
		t.Fatalf("unexpected settings %+v", settings)
	}
	if p.LaunchEnv[key] != original || got.LaunchEnv["OTHER"] != "keep" {
		t.Fatal("profile launch settings changed")
	}
}
