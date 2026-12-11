package agentbox

import (
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentboximage"
	"github.com/leogr/yoloctl/internal/imagejob"
)

func TestPiComposedDockerfile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &Config{
		Agent:    "pi",
		Account:  "fixture",
		Image:    agentboximage.RefAgentbox,
		Features: []string{"yolo.chat.skill"},
	}
	features, err := RuntimeFeatures(cfg)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := agentboximage.PrepareComposed(t.Context(), cfg.Image, features, agentboximage.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := imagejob.DockerfileImages(prepared.Recipe); err != nil {
		t.Fatalf("parse composed Pi Dockerfile: %v", err)
	}
	const install = "npm install -g --prefix=/opt/yoloctl/npm"
	if got := strings.Count(string(prepared.Recipe.Dockerfile), install); got != 1 {
		t.Fatalf("managed npm installs = %d, want 1", got)
	}
}
