package agentboximage

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/features"
)

func TestClaudeObserveRecipeUsesTheLastClaudeInstaller(t *testing.T) {
	names := []string{claudeObserveFeature, "yolo.agent.observe-codex", claudeObserveFeature, "go"}
	manual, err := GenerateDockerfile(RefAgentbox, names)
	if err != nil {
		t.Fatal(err)
	}
	_, composed, installs, err := ComposedImageRef(RefAgentbox, names)
	if err != nil || !installs {
		t.Fatalf("compose installs = %v, err = %v", installs, err)
	}
	const featureHeading = "# Feature: " + claudeObserveFeature + " — "
	for _, recipe := range []string{manual, composed} {
		fragment := claudeObserveFragment()
		index := strings.Index(recipe, fragment)
		if strings.Count(recipe, fragment) != 1 || index < strings.LastIndex(recipe, featureHeading) ||
			index > strings.Index(recipe, "# Feature: go — ") {
			t.Fatalf("the Claude hook must follow the last Claude installer and precede the next feature")
		}
	}
	original, err := features.Lookup(claudeObserveFeature)
	if err != nil {
		t.Fatal(err)
	}
	effective := EffectiveFeature(original)
	if effective.Install == original.Install ||
		!strings.Contains(effective.Install.Dockerfile, claudeObserveFragment()) ||
		strings.Contains(original.Install.Dockerfile, claudeObserveFragment()) {
		t.Fatal("feature inspection must include the hook without mutating the shared registry")
	}
}

func TestClaudeObserveRecipeLeavesOtherReportersAlone(t *testing.T) {
	for _, name := range []string{"yolo.agent.observe-codex", "yolo.agent.observe-agy"} {
		names := []string{name}
		original, err := features.GenerateDockerfile(RefAgentbox, names)
		if err != nil {
			t.Fatal(err)
		}
		manual, err := GenerateDockerfile(RefAgentbox, names)
		if err != nil || manual != original {
			t.Fatalf("%s manual recipe changed, err = %v", name, err)
		}
		_, composed, installs, err := ComposedImageRef(RefAgentbox, names)
		if err != nil || !installs || strings.Contains(composed, claudeObserveFragment()) {
			t.Fatalf("%s composed recipe includes the Claude hook or failed, err = %v", name, err)
		}
	}
}

// A profile may add its own Dockerfile feature after the required reporter.
// A comment copied from a generated recipe documents the dependency.
func TestClaudeObserveRecipePreservesCustomFeatureComments(t *testing.T) {
	t.Setenv("YOLOCTL_HOME", t.TempDir())
	const comment = "# Feature: yolo.agent.observe — required by this image"
	f := features.Feature{Name: "my-tools", Install: &features.Install{
		Kind: features.InstallDockerfile, Dockerfile: comment + "\nENV MY_TOOLS=1",
	}}
	if err := features.SaveUser(f); err != nil {
		t.Fatal(err)
	}
	names := []string{claudeObserveFeature, f.Name}
	control, err := features.GenerateDockerfile(RefAgentbox, names)
	if err != nil || !strings.Contains(control, f.Install.Dockerfile) {
		t.Fatalf("control recipe: %v", err)
	}
	for _, mode := range []string{"manual", "composed"} {
		t.Run(mode, func(t *testing.T) {
			var recipe string
			var err error
			if mode == "manual" {
				recipe, err = GenerateDockerfile(RefAgentbox, names)
			} else {
				_, recipe, _, err = ComposedImageRef(RefAgentbox, names)
			}
			if err != nil {
				t.Fatal(err)
			}
			frag, tail := strings.Index(recipe, claudeObserveFragment()), strings.Index(recipe, comment)
			if frag < 0 || frag >= tail || !strings.Contains(recipe, f.Install.Dockerfile) {
				t.Fatal("wrong fragment placement or changed custom feature")
			}
		})
	}
}
