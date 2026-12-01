package main

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

func TestBoxTemplateOverridePreviewAndApply(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	stubStoppedSpaceResolver(t)
	space, err := spaceconfig.New("default", canonicalTempDir(t), "default")
	if err != nil {
		t.Fatal(err)
	}
	if err := space.Save(); err != nil {
		t.Fatal(err)
	}
	if err := account.New("default", "default").Save(); err != nil {
		t.Fatal(err)
	}
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, boxtemplate.TemplateCatalog, "worker")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const manifest = "agent: none\nworkdir: {mode: ephemeral}\nfeatures: [go]\nsession_command: [/bin/echo, ready]\n"
	if err := os.WriteFile(filepath.Join(dir, boxtemplate.ManifestFile), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}

	savedTarget := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = savedTarget })
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "default", DiskID: space.AccountDiskID,
			Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				req.Flags["space"] = []string{req.Space}
				worker := newRootCmd()
				args, err := controllerCommandArgs(worker, req)
				if err != nil {
					return err
				}
				worker.SetArgs(args)
				worker.SetOut(streams.Out)
				worker.SetErr(streams.Err)
				return worker.ExecuteContext(ctx)
			}}, nil
	}

	inherited := []string{"/bin/echo", "ready"}
	for _, tc := range []struct {
		name        string
		flags       []string
		command     []string
		features    map[string]string
		network     string
		openNetwork bool
		declared    []string
	}{
		{"inherited", nil, inherited, map[string]string{"go": "template"}, "default", false, nil},
		{"cleared", []string{"--session-command="}, nil, map[string]string{"go": "template"}, "default", false, nil},
		{"emptyarg", []string{"--session-command=/bin/echo", "--session-command="}, []string{"/bin/echo", ""}, map[string]string{"go": "template"}, "default", false, nil},
		{"added", []string{"--feature", "github"}, inherited, map[string]string{"go": "template", "github": "override"}, "default", false, nil},
		{"replaced", []string{"--features", "github"}, inherited, map[string]string{"github": "override"}, "default", false, nil},
		{"preset", []string{"--operator"}, inherited, map[string]string{"go": "template", "yolo.space.operator": "operator", "yolo.chat.skill": "operator"}, "operator", true, nil},
		{"confined", []string{"--operator", "--feature", "yolo.chat.skill", "--unconfined-network=false"}, inherited, map[string]string{"go": "template", "yolo.space.operator": "operator", "yolo.chat.skill": "override,operator"}, "override", false, nil},
		{
			name:  "profile",
			flags: []string{"--agent", "claude", "--session-command="},
			features: map[string]string{
				"go": "template", "claude": "profile/claude", "github": "profile/claude",
				"yolo.agent.observe": "profile/claude", "yolo.team.skill": "default",
			},
			network:  "default",
			declared: []string{"go"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"box", "create", tc.name, "--space", "default", "--template", "user/worker", "--manifest-only"}, tc.flags...)
			out, _, err := execCmd(t, newClientRootCmd(), "", append(slices.Clone(args), "--preview", "--json")...)
			if err != nil {
				t.Fatalf("preview: %v", err)
			}
			var p templatePreview
			if err := json.Unmarshal([]byte(out), &p); err != nil {
				t.Fatal(err)
			}
			origins := make(map[string]string)
			for _, feature := range p.Features {
				origins[feature.Name] = strings.Join(feature.Origins, ",")
			}
			if !maps.Equal(origins, tc.features) {
				t.Errorf("feature origins = %v, want %v", origins, tc.features)
			}
			if origin := p.Origins["unconfined-network"]; origin != tc.network || (p.Network.Mode == "open") != tc.openNetwork {
				t.Errorf("network = %s (%s), want open=%t (%s)", p.Network.Mode, origin, tc.openNetwork, tc.network)
			}
			_, _, err = execCmd(t, newClientRootCmd(), "", append(slices.Clone(args), "--expect-preview", p.Digest)...)
			if err != nil {
				t.Fatalf("apply: %v", err)
			}
			cfg, err := agentbox.Load("default", tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.SessionCommand, tc.command) {
				t.Errorf("saved command = %q, want %q", cfg.SessionCommand, tc.command)
			}
			if cfg.UnconfinedNetwork != tc.openNetwork {
				t.Errorf("saved open network = %t, want %t", cfg.UnconfinedNetwork, tc.openNetwork)
			}
			want := tc.declared
			if want == nil {
				want = slices.Sorted(maps.Keys(tc.features))
			}
			if !slices.Equal(want, slices.Sorted(slices.Values(cfg.Features))) {
				t.Errorf("saved features = %v, want %v", cfg.Features, want)
			}
		})
	}
}
