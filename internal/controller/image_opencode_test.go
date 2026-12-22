package controller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

func TestOpenCodeImageRegistration(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const manifest = `{"name":"@opencode/cli","version":"2.6.6"}`
	const capture = manifest + `
"/tmp/fresh"
{"location":{"directory":"/tmp/fresh"},"data":[{"enabled":true,"providerID":"opencode","id":"gpt-6.2-sol","name":"Sol","variants":[{"id":"high"}]}]}`
	const platform = "linux/arm64"
	write(agentnpm.PackageJSON(modelcatalog.OpenCodePackage), manifest)
	for _, raw := range []string{"", "{", capture + "{}", strings.Replace(capture, "2.6.6", "2.6.5", 1), capture} {
		write(modelcatalog.OpenCodeArtifact, raw)
		got, err := readOpenCodeModels(root, platform)
		if err != nil || (raw == capture) != (got != nil) {
			t.Fatalf("capture %q returned %v %v", raw, got, err)
		}
		if got == nil {
			continue
		}
		image := "sha256:" + strings.Repeat("a", 64)
		reg := modelcatalog.Registry{Root: t.TempDir()}
		if err := reg.Save(image, platform, modelcatalog.ImageModels{OpenCode: got}); err != nil {
			t.Fatal(err)
		}
		table, err := reg.OpenCode(image, "container", platform)
		if err != nil {
			t.Fatal(err)
		}
		if r := table.Resolve("OpenCode", "opencode/sol", "high"); r.Key != "opencode/gpt-6.2-sol" || r.Level != "high" {
			t.Fatal(r)
		}
	}
	path := filepath.Join(root, modelcatalog.OpenCodeArtifact)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", path); err != nil {
		t.Fatal(err)
	}
	if _, err := readOpenCodeModels(root, platform); err == nil {
		t.Fatal("unsafe storage read was ignored")
	}
}
