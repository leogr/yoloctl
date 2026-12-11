package boxtemplate

import "testing"

func TestManagedModelTemplateYAML(t *testing.T) {
	settings, _, err := parseManifest([]byte("model: opus\neffort: ''\n"))
	if err != nil || settings.Model != "opus" || settings.Effort != "" ||
		!settings.Has("model") || !settings.Has("effort") {
		t.Fatalf("lost model or explicit empty effort: %+v, %v", settings, err)
	}
	if _, _, err := parseManifest([]byte("effrot: medium\n")); err == nil {
		t.Fatal("strict template decoder accepted an unknown setting")
	}
}
