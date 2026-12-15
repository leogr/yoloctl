package agentprofile

import "testing"

func TestBuiltinTeamAdapters(t *testing.T) {
	for name, want := range map[string]TeamAdapter{
		"claude": TeamClaude, "codex": TeamCodex, "opencode": TeamOpenCode,
		"agy": TeamAgy, "pi": TeamPi, "custom": TeamNone, "none": TeamNone, "": TeamNone,
	} {
		if got := BuiltinTeamAdapter(name); got != want {
			t.Errorf("BuiltinTeamAdapter(%q) = %v, want %v", name, got, want)
		}
	}
}
