package main

import (
	"context"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/container"
)

func TestAgentStatusSkipsAgentlessBoxes(t *testing.T) {
	for _, label := range []string{"", agentbox.LabelAgent + "=none"} {
		rows := buildAgentStatusRows(context.Background(), []agentboxRow{{
			Space: "s", Container: container.Container{Name: "shell", Status: "Up", Labels: label},
		}}, agentStatusOptions{})
		if len(rows) != 0 {
			t.Fatalf("labels %q: agentless box reported as %+v", label, rows)
		}
	}
}
