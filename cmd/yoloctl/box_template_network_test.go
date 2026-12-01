package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

func TestTemplatePreviewShowsChangedEgress(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	stubStoppedSpaceResolver(t)
	space, err := spaceconfig.New("default", canonicalTempDir(t), "default")
	if err != nil {
		t.Fatal(err)
	}
	if err := space.Save(); err != nil {
		t.Fatal(err)
	}
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel, data string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(boxtemplate.TemplateCatalog, "reviewer", boxtemplate.ManifestFile), "agent: none\nworkdir: {mode: ephemeral}\ncapabilities: [review-network]\n")
	change := func(host, port string) {
		write("capabilities/review-network.yaml", "name: review-network\ngrants:\n  network:\n    egress:\n    - hosts: ["+host+"]\n      ports: ["+port+"]\n      binaries: [/usr/bin/curl]\n")
	}
	run := func(extra ...string) (string, error) {
		args := []string{"box", "create", "ivy", "--space", "default", "--template", "user/reviewer", "--manifest-only"}
		out, _, err := execCmd(t, newRootCmd(), "", append(args, extra...)...)
		return out, err
	}
	preview := func(extra ...string) templatePreview {
		t.Helper()
		text, err := run(append([]string{"--preview", "--json"}, extra...)...)
		if err != nil {
			t.Fatal(err)
		}
		var p templatePreview
		if err := json.Unmarshal([]byte(text), &p); err != nil || p.Digest == "" {
			t.Fatalf("invalid preview %v", err)
		}
		return p
	}
	checkEgress := func(p templatePreview, host string, port int) {
		t.Helper()
		if p.Network.Mode != "confined" || len(p.Network.Egress) != 1 {
			t.Fatalf("unexpected network preview: %+v", p.Network)
		}
		grant := p.Network.Egress[0]
		if grant.Capability != "review-network" || !slices.Equal(grant.Binaries, []string{"/usr/bin/curl"}) || len(grant.Endpoints) != 1 {
			t.Fatalf("unexpected egress grant: %+v", grant)
		}
		endpoint := grant.Endpoints[0]
		if endpoint.Host != host || !slices.Equal(endpoint.Ports, []int{port}) {
			t.Fatalf("egress endpoint %+v, want %s:%d", endpoint, host, port)
		}
	}
	const first, second = "registry.example.test", "packages.example.test"
	change(first, "443")
	before := preview()
	checkEgress(before, first, 443)
	change(second, "8443")
	after := preview()
	checkEgress(after, second, 8443)
	if open := preview("--unconfined-network"); open.Network.Mode != "open" || len(open.Network.Egress) != 0 {
		t.Fatalf("open egress presented confined grants: %+v", open.Network)
	}
	if after.Digest == before.Digest {
		t.Fatal("digest did not detect grant change")
	}
	_, err = run("--expect-preview", before.Digest)
	if err == nil || !strings.Contains(err.Error(), "preview changed") {
		t.Fatalf("stale apply: %v", err)
	}
	if _, err := run("--expect-preview", after.Digest); err != nil {
		t.Fatal(err)
	}
	cfg, err := agentbox.Load("default", "ivy")
	if err != nil {
		t.Fatal(err)
	}
	policy, err := agentbox.ComposePolicy(cfg)
	if err != nil || !strings.Contains(string(policy), second) || !strings.Contains(string(policy), "8443") {
		t.Fatalf("created policy did not have the selected endpoint: %v", err)
	}
}
