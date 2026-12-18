package agentprofile

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestBuiltinsDeclareTheirAdapter: each shipped profile names its own adapter.
func TestBuiltinsDeclareTheirAdapter(t *testing.T) {
	names, err := BuiltinNames()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names, Adapters()) {
		t.Fatalf("built-in profiles %v, adapters %v", names, Adapters())
	}
	for _, name := range names {
		p, err := Lookup(name)
		if err != nil {
			t.Fatal(err)
		}
		if p.Adapter != name || AdapterOf(name) != name {
			t.Errorf("%s: adapter %q, resolved %q", name, p.Adapter, AdapterOf(name))
		}
	}
}

// TestAdapterOfReadsTheProfile: a custom profile selects the adapter it
// declares; no adapter, an unknown name and none select nothing.
func TestAdapterOfReadsTheProfile(t *testing.T) {
	dir := setupTestConfig(t)
	agents := filepath.Join(dir, "yoloctl", "agents")
	if err := os.MkdirAll(agents, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"my-codex": "name: my-codex\nadapter: codex\nimage: img\ncommand: codex\n",
		"plain":    "name: plain\nimage: img\ncommand: plain\n",
	} {
		if err := os.WriteFile(filepath.Join(agents, name+".yaml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for agent, want := range map[string]string{
		"my-codex": "codex", "plain": "", "missing": "", "none": "", "": "", "claude": "claude",
	} {
		if got := AdapterOf(agent); got != want {
			t.Errorf("AdapterOf(%q) = %q, want %q", agent, got, want)
		}
	}
	if BuiltinRecipeAdapter(AdapterOf("my-codex")) != RecipeStatusPanel || !BuiltinAIRCResume(AdapterOf("my-codex")) ||
		ModelAdapterFor(AdapterOf("my-codex")) != ModelCodex || BuiltinTeamAdapter(AdapterOf("my-codex")) != TeamCodex {
		t.Fatal("a Codex copy does not select the Codex adapter")
	}
	if BuiltinRecipeAdapter(AdapterOf("plain")) != RecipeUnsupported || ModelAdapterFor(AdapterOf("plain")) != ModelNative ||
		BuiltinTeamAdapter(AdapterOf("plain")) != TeamNone || BuiltinAIRCResume(AdapterOf("plain")) {
		t.Fatal("a profile without an adapter selected built-in behaviour")
	}
}

// TestAdapterTablesAreKeyedByAdapter: the tables answer an adapter, not a
// profile name.
func TestAdapterTablesAreKeyedByAdapter(t *testing.T) {
	if BuiltinRecipeAdapter("my-pi") != RecipeUnsupported || BuiltinRecipeAdapter("pi") != RecipeHolderExtension {
		t.Fatal("recipe adapter is not keyed by adapter")
	}
	if ModelAdapterFor("my-agy") != ModelNative || ModelAdapterFor("agy") != ModelAgy {
		t.Fatal("model adapter is not keyed by adapter")
	}
}

func TestValidateAdapter(t *testing.T) {
	p := Profile{Name: "x", Image: "img", Command: "x", Adapter: "gemini"}
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), `adapter "gemini"`) ||
		!strings.Contains(err.Error(), "agy, claude, codex, opencode, pi") {
		t.Fatalf("unknown adapter: %v", err)
	}
	for _, a := range append(Adapters(), "") {
		p.Adapter = a
		if err := p.Validate(); err != nil {
			t.Fatalf("adapter %q: %v", a, err)
		}
	}
}
