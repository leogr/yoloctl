package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxdata"
	"github.com/leogr/yoloctl/internal/boxendpoint"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/browserbridge"
	"github.com/leogr/yoloctl/internal/capabilities"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/modelcatalog"
)

const inspectSecretLiteral = "topsecret-literal-value"

func TestInspectCodexCatalogUsesTheContainerImage(t *testing.T) {
	const platform = "linux/amd64"
	registry := modelcatalog.Registry{Root: t.TempDir()}
	first := "sha256:" + strings.Repeat("a", 64)
	second := "sha256:" + strings.Repeat("b", 64)
	table, err := modelcatalog.NormalizeCodex([]byte(`{"models":[{"slug":"gpt-6.2-sol","visibility":"list"}]}`), "0.175.0", platform)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(first, platform, modelcatalog.ImageModels{CodexVersion: table.Version, Codex: table}); err != nil {
		t.Fatal(err)
	}
	if err := registry.Save(second, platform, modelcatalog.ImageModels{CodexVersion: "0.176.0"}); err != nil {
		t.Fatal(err)
	}

	runtime := &inspectRuntime{Image: "local/codex:current", imageDigest: first}
	models, reason := inspectCodexImageModels(runtime, boxstate.RuntimeRunning, registry, platform, "coder", "work")
	if models == nil || models.CodexVersion != "0.175.0" || !models.CodexCatalog || reason != "" {
		t.Fatalf("retained container: %+v, %q", models, reason)
	}
	// A replacement can keep the desired tag while gaining a different
	// actual image and installed version, including a missing catalog.
	runtime.imageDigest = second
	models, reason = inspectCodexImageModels(runtime, boxstate.RuntimeRunning, registry, platform, "coder", "work")
	if models == nil || models.CodexVersion != "0.176.0" || models.CodexCatalog || !strings.Contains(reason, "yoloctl box reconcile coder --space work --rebuild") {
		t.Fatalf("replacement container: %+v, %q", models, reason)
	}
	models, reason = inspectCodexImageModels(nil, boxstate.RuntimeMissing, registry, platform, "coder", "work")
	if models != nil || !strings.Contains(reason, "build a composed image") {
		t.Fatalf("missing container: %+v, %q", models, reason)
	}
}

func TestInspectCodexTeamRetainsInstalledChatLayout(t *testing.T) {
	projection := agentnpm.CodexRequirementsEnv + "=1"
	details := &container.Details{
		Name: "coder", MountsObserved: true,
		Env: []string{projection, "UNRELATED=" + inspectSecretLiteral},
		Labels: map[string]string{
			agentbox.LabelPromptText: "solo:" + agentbox.PromptTextVersion(agentbox.ModeSolo),
			managedchat.LayoutLabel:  managedchat.FixedLayout,
			"unrelated":              inspectSecretLiteral,
		},
	}
	team := inspectCodexTeamDetails(details)
	if team == nil || !team.MountsObserved || team.Labels[managedchat.RoleLabel] != "" {
		t.Fatalf("expected the pre-enrollment inspection, got %+v", team)
	}
	cfg := &agentbox.Config{}
	cfg.ObserveChatLayout(team)
	if !cfg.FixedChatInstalled() {
		t.Fatal("reduced Codex inspection dropped the fixed chat layout")
	}
	if len(team.Env) != 1 || team.Env[0] != projection || team.Labels["unrelated"] != "" {
		t.Fatal("reduced Codex inspection retained unrelated environment or labels")
	}
}

func inspectTestConfig() *agentbox.Config {
	return &agentbox.Config{
		SchemaVersion:  1,
		Name:           "coder",
		Space:          "default",
		Agent:          "claude",
		Image:          "yoloctl/agentbox:ubuntu-24.04",
		AgentExtraArgs: []string{"--model", "opus"},
		Workdir:        agentbox.Workdir{Mode: "host", Source: "/home/me/code/myrepo", Canonical: "/home/me/code/myrepo"},
		Features:       []string{"claude", "github"},
		Capabilities:   []string{capabilities.WorkdirWriteCapability},
		Ports:          []agentbox.Port{{Target: 3000, Published: 3000}},
		Env: map[string]agentbox.EnvVar{
			"MY_SECRET": {Literal: inspectSecretLiteral},
			"API_KEY":   {Literal: "another-value"},
		},
	}
}

// TestEnvKeysOnly is the runtime-env redaction guard: only KEYS are ever
// extracted from a container's "KEY=VALUE" env list — never the values.
func TestEnvKeysOnly(t *testing.T) {
	got := envKeysOnly([]string{"FOO=bar", "HOME=/root", "MY_SECRET=topsecret", "BARE", "=novalue"})
	want := []string{"BARE", "FOO", "HOME", "MY_SECRET"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("envKeysOnly = %v, want %v", got, want)
	}
	joined := strings.Join(got, " ")
	for _, leak := range []string{"bar", "/root", "topsecret", "novalue"} {
		if strings.Contains(joined, leak) {
			t.Errorf("envKeysOnly leaked a value %q in %v", leak, got)
		}
	}
}

// TestBuildInspectManifestRedaction verifies the manifest view exposes env
// KEYS only, never values. The inspectEnv struct has no value field at all, so
// leakage is structurally impossible — this test pins the key-only mapping.
func TestBuildInspectManifestRedaction(t *testing.T) {
	m := buildInspectManifest(inspectTestConfig())
	if len(m.Env) != 2 {
		t.Fatalf("expected 2 env entries, got %d: %+v", len(m.Env), m.Env)
	}
	// Sorted by key: API_KEY before MY_SECRET.
	if m.Env[0].Key != "API_KEY" {
		t.Errorf("Env[0].Key = %q, want API_KEY", m.Env[0].Key)
	}
	if m.Env[1].Key != "MY_SECRET" {
		t.Errorf("Env[1].Key = %q, want MY_SECRET", m.Env[1].Key)
	}
	if m.Workdir.Mode != "host" || m.Workdir.ContainerPath != "/workdir/home/me/code/myrepo" {
		t.Errorf("workdir = %+v, want host mirrored under /workdir", m.Workdir)
	}
	if strings.Join(m.AgentExtraArgs, " ") != "--model opus" {
		t.Errorf("AgentExtraArgs = %v, want [--model opus]", m.AgentExtraArgs)
	}
	// The manifest's port (declared without host_ip/protocol) is shown in the
	// RESOLVED full form: host_ip 127.0.0.1 and protocol tcp folded in.
	if len(m.Ports) != 1 {
		t.Fatalf("expected 1 port, got %d: %+v", len(m.Ports), m.Ports)
	}
	if got := m.Ports[0]; got.HostIP != "127.0.0.1" || got.Published != 3000 || got.Target != 3000 || got.Protocol != "tcp" {
		t.Errorf("port = %+v, want resolved {127.0.0.1 published:3000 target:3000 tcp}", got)
	}
}

// TestBuildInspectEffectiveCaps verifies the effective-capability section
// resolves each grant with its origin. Under the single capability boundary
// (agent → features → capabilities) the origins are: explicit
// (fs.workdir.write on the manifest), feature (network.anthropic from the
// claude feature), and feature (network.github from the github feature) — there
// is no profile origin.
func TestBuildInspectEffectiveCaps(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // so the claude profile installs + resolves
	caps, errStr := buildInspectEffectiveCaps(inspectTestConfig())
	if errStr != "" {
		t.Fatalf("buildInspectEffectiveCaps: %s", errStr)
	}
	origins := map[string]string{}
	for _, c := range caps {
		origins[c.Name] = strings.Join(c.Origins, ",")
	}
	for name, wantOrigin := range map[string]string{
		capabilities.WorkdirWriteCapability: "explicit",
		"network.anthropic":                 "feature",
		"network.github":                    "feature",
	} {
		got, ok := origins[name]
		if !ok {
			t.Errorf("effective set missing %q; got %v", name, origins)
			continue
		}
		if !strings.Contains(got, wantOrigin) {
			t.Errorf("capability %q origins = %q, want to include %q", name, got, wantOrigin)
		}
	}
}

// TestBuildInspectPolicy checks the computed-policy section carries the
// generated YAML + a sha256, and is the "composed" source for a feature box.
func TestBuildInspectPolicy(t *testing.T) {
	p, errStr := buildInspectPolicy(inspectTestConfig(), nil)
	if errStr != "" {
		t.Fatalf("buildInspectPolicy error: %s", errStr)
	}
	if p.Source != "composed" {
		t.Errorf("policy source = %q, want composed", p.Source)
	}
	if !strings.HasPrefix(p.SHA256, "sha256:") || len(p.SHA256) != len("sha256:")+64 {
		t.Errorf("policy sha %q is not a sha256:<64hex>", p.SHA256)
	}
	for _, want := range []string{"network_policies", "anthropic", "github", "filesystem_policy"} {
		if !strings.Contains(p.YAML, want) {
			t.Errorf("computed policy YAML missing %q", want)
		}
	}
}

// TestInspectReportJSONNoSecretLeak is the end-to-end redaction guarantee:
// a report assembled from a config with a literal env value must marshal to
// JSON that contains the env KEYS but never any env value.
func TestInspectReportJSONNoSecretLeak(t *testing.T) {
	cfg := inspectTestConfig()
	policy, _ := buildInspectPolicy(cfg, nil)
	report := inspectReport{
		Identity: inspectIdentity{Space: "default", Name: "coder", Agent: "claude", State: "configured"},
		Manifest: buildInspectManifest(cfg),
		Policy:   policy,
		Runtime: &inspectRuntime{
			EnvKeys: envKeysOnly([]string{"API_KEY=" + inspectSecretLiteral, "PATH=/usr/bin"}),
		},
		Drift: inspectDrift{State: "in_sync"},
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if strings.Contains(s, inspectSecretLiteral) {
		t.Fatalf("inspect JSON leaked the secret literal value:\n%s", s)
	}
	for _, want := range []string{`"MY_SECRET"`, `"API_KEY"`} {
		if !strings.Contains(s, want) {
			t.Errorf("inspect JSON missing expected (non-secret) env key %s", want)
		}
	}
}

// TestWriteInspectHumanSmoke renders the human view and checks the section
// scaffolding is present and no secret leaked.
func TestWriteInspectHumanSmoke(t *testing.T) {
	cfg := inspectTestConfig()
	policy, _ := buildInspectPolicy(cfg, nil)
	report := inspectReport{
		Identity: inspectIdentity{
			Space: "default", Name: "coder", Agent: "claude", State: "running",
			Declaration: "declared", RuntimeState: "running", SessionState: "running", DriftState: "in_sync",
			SchemaVersion: 1, ConfigPath: "/cfg/coder.yaml", ManifestHash: "sha256:abc",
		},
		Manifest: buildInspectManifest(cfg),
		Policy:   policy,
		Drift:    inspectDrift{State: "in_sync", Strategy: "none (in sync)"},
	}
	var buf bytes.Buffer
	if err := writeInspectHuman(&buf, report); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"Box:      coder", "Manifest (declared desired state)",
		"Computed OpenShell policy", "Runtime container", "Drift",
		"Agent extra args: --model opus",
		"MY_SECRET = (redacted)", "API_KEY = (redacted)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("human inspect output missing %q\n---\n%s", want, out)
		}
	}
	if strings.Contains(out, inspectSecretLiteral) {
		t.Fatalf("human inspect output leaked secret literal:\n%s", out)
	}
}

// box inspect's computed policy lists a declared read-only extra mount under
// read_only (the stress-test box: --mount SRC:/mnt/x:ro).
func TestBuildInspectPolicyListsExtraMount(t *testing.T) {
	cfg := inspectTestConfig()
	cfg.Mounts = append(cfg.Mounts, agentbox.Mount{Source: "/workdir/home/me/docs", Target: "/mnt/x", ReadOnly: true})
	p, errStr := buildInspectPolicy(cfg, nil)
	if errStr != "" {
		t.Fatalf("buildInspectPolicy error: %s", errStr)
	}
	ro := p.YAML[strings.Index(p.YAML, "read_only:"):strings.Index(p.YAML, "read_write:")]
	if !strings.Contains(ro, "- /mnt/x\n") {
		t.Fatalf("computed policy does not grant the read-only mount:\n%s", p.YAML)
	}
}

func TestInspectHelperFamilies(t *testing.T) {
	sha, qualification := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, tc := range []struct {
		name, saved, first, installed string
		otherDrift, strategy          string
		wantDrift                     boxstate.DriftState
		pending, qualificationFailed  bool
	}{
		{name: "default Rust", first: "rust", installed: "rust", wantDrift: boxstate.DriftInSync},
		{name: "default on recorded Go", first: "go", installed: "go", wantDrift: boxstate.DriftNeedsRecreate, pending: true},
		{name: "Go replaced with desired Rust", saved: "rust", first: "go", installed: "rust", wantDrift: boxstate.DriftInSync},
		{name: "Rust replaced with desired Go", saved: "go", first: "rust", installed: "go", wantDrift: boxstate.DriftInSync},
		{name: "new mismatch", saved: "rust", first: "rust", installed: "go", wantDrift: boxstate.DriftNeedsRecreate, pending: true},
		{name: "unverified replacement", saved: "rust", first: "go", qualificationFailed: true, strategy: "unavailable", wantDrift: boxstate.DriftUnknown},
		{name: "unknown after matching Rust", first: "rust", qualificationFailed: true, strategy: "unavailable", wantDrift: boxstate.DriftUnknown},
		{name: "unknown with policy change", first: "rust", otherDrift: "policy", qualificationFailed: true, strategy: "restart", wantDrift: boxstate.DriftNeedsRestart},
		{name: "unknown with port change", first: "rust", otherDrift: "port", qualificationFailed: true, strategy: "live (port forwards)", wantDrift: boxstate.DriftLiveOnly},
		{name: "unknown with image change", first: "rust", otherDrift: "image", qualificationFailed: true, strategy: "recreate", wantDrift: boxstate.DriftNeedsRecreate},
		{name: "both reads failed", otherDrift: "error", qualificationFailed: true, wantDrift: boxstate.DriftError},
		{name: "container disappeared", first: "rust", otherDrift: "gone", strategy: "unavailable", wantDrift: boxstate.DriftUnknown},
		{name: "pre-native", wantDrift: boxstate.DriftInSync},
		{name: "privileged", otherDrift: "privileged", wantDrift: boxstate.DriftInSync},
		{name: "independent policy restart", first: "go", installed: "rust", otherDrift: "policy", strategy: "restart", wantDrift: boxstate.DriftNeedsRestart},
		{name: "pending helper and forward", first: "rust", installed: "go", otherDrift: "port", strategy: "live (port forwards)", wantDrift: boxstate.DriftNeedsRecreate, pending: true},
		{name: "independent recreate", first: "go", installed: "rust", otherDrift: "image", strategy: "recreate", wantDrift: boxstate.DriftNeedsRecreate},
		{name: "partial drift", installed: "go", otherDrift: "error", wantDrift: boxstate.DriftError, pending: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := savedNoneBox(t, "coder")
			cfg.Privileged = tc.otherDrift == "privileged"
			if tc.saved != "" {
				cfg.OpenShellHelper = new(agentbox.HelperFamily(tc.saved))
			}
			if tc.otherDrift == "port" {
				cfg.Ports = []agentbox.Port{{Published: 2111, Target: 2222}}
			}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			fakeDriftResolver(t, cfg, "Up", cfg.Image, cfg.Image)
			resolver := newBoxStateResolver()
			inspect := resolver.InspectActual
			resolver.InspectActual = func(ctx context.Context, c *agentbox.Config) (agentbox.ActualState, error) {
				a, err := inspect(ctx, c)
				a.InstalledHelper = tc.first
				switch tc.otherDrift {
				case "policy":
					a.PolicyContent = []byte("old policy")
				case "image":
					a.Image = "old-image"
				case "error":
					return a, errors.New("fixture drift unavailable")
				case "privileged":
					a.Runtime = agentbox.RuntimeEvidence{Mode: agentbox.RuntimeModePrivileged, Protocol: boxendpoint.ProtocolVersion}
				}
				return a, err
			}
			newBoxStateResolver = func() boxstate.Resolver { return resolver }
			previous := readInspectRuntime
			t.Cleanup(func() { readInspectRuntime = previous })
			readInspectRuntime = func(context.Context, string, string, *inspectPolicy) (*inspectRuntime, string) {
				if tc.otherDrift == "gone" {
					return nil, "container disappeared"
				}
				rt := &inspectRuntime{OpenShellHelper: tc.installed, Image: cfg.Image}
				if tc.qualificationFailed {
					return rt, "native OpenShell helper qualification unavailable"
				}
				if tc.installed != "" {
					rt.HelperSHA256, rt.QualificationSHA256 = sha, qualification
				}
				return rt, ""
			}

			desired, err := cfg.DeclaredHelperFamily()
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			cmd := newAgentboxInspectCmd()
			cmd.SetArgs([]string{cfg.Name, "--space", cfg.Space, "--json"})
			cmd.SetOut(&out)
			if err := cmd.ExecuteContext(t.Context()); err != nil {
				t.Fatal(err)
			}
			var r inspectReport
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
			strategy := tc.strategy
			if strategy == "" && tc.wantDrift != boxstate.DriftError {
				strategy = "none (in sync)"
				if tc.pending {
					strategy = "explicit recreate for helper"
				}
			}
			state := boxstate.DisplayRunning
			if tc.wantDrift != boxstate.DriftInSync && tc.wantDrift != boxstate.DriftUnknown {
				state = boxstate.DisplayDrifted
			}
			if r.Manifest == nil || r.Manifest.OpenShellHelper != desired || r.Identity.State != string(state) ||
				r.Identity.DriftState != string(tc.wantDrift) || r.Drift.State != r.Identity.DriftState || r.Drift.Strategy != strategy {
				t.Fatalf("manifest or drift: %+v, %+v, %+v", r.Manifest, r.Identity, r.Drift)
			}
			// Check omission as well as decoded values for the public JSON fields.
			var fields struct{ Manifest, Runtime map[string]json.RawMessage }
			if err := json.Unmarshal(out.Bytes(), &fields); err != nil {
				t.Fatal(err)
			}
			for _, f := range []struct {
				obj       map[string]json.RawMessage
				key, want string
			}{
				{fields.Manifest, "openshell_helper", desired}, {fields.Runtime, "openshell_helper", tc.installed},
				{fields.Runtime, "openshell_helper_sha256", sha}, {fields.Runtime, "openshell_qualification_sha256", qualification},
			} {
				want := f.want
				if f.key != "openshell_helper" && tc.installed == "" {
					want = ""
				}
				raw, exists := f.obj[f.key]
				if exists != (want != "") || exists && string(raw) != "\""+want+"\"" {
					t.Fatalf("%s = %s, want %q", f.key, raw, want)
				}
			}
			out.Reset()
			if err := writeInspectHuman(&out, r); err != nil {
				t.Fatal(err)
			}
			if tc.qualificationFailed {
				if r.RuntimeError == "" || !strings.Contains(out.String(), r.RuntimeError) || !strings.Contains(out.String(), "Image:        "+cfg.Image) {
					t.Fatalf("partial runtime missing error or observed image: %s", out.String())
				}
			}
			if tc.wantDrift == boxstate.DriftUnknown && (r.Drift.Reason == "" || r.Drift.Reason != r.RuntimeError) {
				t.Fatalf("unknown drift lacks its read error: %+v", r.Drift)
			}
			remedy := "Apply with yoloctl box recreate coder --space work."
			reasons := strings.Join(r.Drift.Reasons, "\n")
			expectedReason := "box uses the " + tc.installed + " OpenShell helper and its declaration selects " + desired
			defaultChange := tc.pending && tc.saved == ""
			if defaultChange {
				expectedReason = "This box uses the Go OpenShell helper. Rust is now the default because openshell_helper is omitted."
			}
			if r.Drift.DefaultHelperChange != defaultChange || strings.Contains(reasons, remedy) != tc.pending || strings.Contains(out.String(), remedy) != tc.pending ||
				(tc.pending && !strings.Contains(reasons, expectedReason)) ||
				strings.Contains(out.String(), "Installed OpenShell helper: "+tc.installed) != (tc.installed != "") ||
				strings.Contains(out.String(), sha) != (tc.installed != "") || strings.Contains(out.String(), qualification) != (tc.installed != "") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestDiffHelperChoiceBesideReconcileActions(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &agentbox.Config{Name: "trial", Space: "work", Agent: "none", Account: "none", Image: "ubuntu:24.04", Workdir: agentbox.NewEphemeralWorkdir("trial")}
	image, _, err := agentbox.ResolvedImage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := agentbox.ComposePolicy(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, installed, action string }{
		{"matching", "rust", "PLAN: no changes"}, {"unknown", "", "PLAN: no changes"}, {"pending", "go", ""},
		{"policy", "go", "PLAN: restart container"}, {"forward", "go", "PLAN: live port-forward updates only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decl := *cfg
			actual := agentbox.ActualState{Exists: true, Image: image, ReadOnlyWD: !decl.WorkdirWritable(), PolicyContent: policy, InstalledHelper: tc.installed, BrowserMountVerified: true}
			switch tc.name {
			case "policy":
				actual.PolicyContent = []byte("previous policy")
			case "forward":
				decl.Ports = []agentbox.Port{{Published: 2111, Target: 2222}}
			}
			var buf bytes.Buffer
			if err := printDryRun(&buf, &decl, actual); err != nil {
				t.Fatal(err)
			}
			out := buf.String()
			pending := tc.installed == "go"
			if strings.Contains(out, agentbox.DefaultHelperChange) != pending ||
				strings.Contains(out, "yoloctl box recreate trial --space work") != pending ||
				strings.Contains(out, "PLAN:") != (tc.action != "") || !strings.Contains(out, tc.action) {
				t.Fatal(out)
			}
		})
	}
}

func TestInspectPolicyNeedsObservedContainerOrKnownAbsence(t *testing.T) {
	for _, tc := range []struct {
		name      string
		container bool
		inspectOK bool
	}{
		{name: "missing"},
		{name: "retained with inspect error", container: true},
		{name: "verified pre-mount", container: true, inspectOK: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			cfg := &agentbox.Config{
				Name: "coder", Space: "default", Agent: "none", Account: "none", Image: "img:desired",
				Workdir: agentbox.NewEphemeralWorkdir("coder"),
			}
			if err := cfg.Save(); err != nil {
				t.Fatal(err)
			}
			var containers []container.Container
			if tc.container {
				containers = []container.Container{{Name: cfg.Name, Image: cfg.Image, Status: "Up"}}
			}
			withCompletionResolver(t, containers)
			resolver := newBoxStateResolver()
			resolver.ComposePolicy = nil
			inspectionError := errors.New("retained container mount inspection failed")
			oldPolicy := preMountFixturePolicy(t, cfg)
			resolver.InspectActual = func(context.Context, *agentbox.Config) (agentbox.ActualState, error) {
				if !tc.inspectOK {
					return agentbox.ActualState{}, inspectionError
				}
				return agentbox.ActualState{Exists: true, Image: cfg.Image, ReadOnlyWD: true, PolicyContent: oldPolicy}, nil
			}
			newBoxStateResolver = func() boxstate.Resolver { return resolver }
			previous := readInspectRuntime
			t.Cleanup(func() { readInspectRuntime = previous })
			readInspectRuntime = func(context.Context, string, string, *inspectPolicy) (*inspectRuntime, string) {
				return nil, ""
			}
			var output bytes.Buffer
			cmd := newAgentboxInspectCmd()
			cmd.SetArgs([]string{cfg.Name, "--space", cfg.Space, "--json"})
			cmd.SetOut(&output)
			if err := cmd.ExecuteContext(t.Context()); err != nil {
				t.Fatal(err)
			}
			var report inspectReport
			if err := json.Unmarshal(output.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if tc.container && !tc.inspectOK {
				if report.Policy != nil || !strings.Contains(report.PolicyError, inspectionError.Error()) {
					t.Fatalf("unverified container emitted policy %v with error %q", report.Policy != nil, report.PolicyError)
				}
				return
			}
			if report.Policy == nil || report.Policy.SHA256 == "" || report.PolicyError != "" {
				t.Fatalf("policy unavailable for %s: %q", tc.name, report.PolicyError)
			}
			if got := strings.Contains(report.Policy.YAML, browserbridge.Mount); got == tc.container {
				t.Fatalf("program grant present=%v for %s", got, tc.name)
			}
		})
	}
}

func TestInspectCodexShowsTheRepairForMissingCatalogOrDefaults(t *testing.T) {
	registry := modelcatalog.Registry{Root: t.TempDir()}
	const platform = "linux/amd64"
	const command = "yoloctl box reconcile coder --space work --rebuild"
	rt := &inspectRuntime{imageDigest: "sha256:" + strings.Repeat("a", 64), containerID: "existing", codexProjection: true}
	cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "codex", Model: "sol"}
	selection, reason := inspectCodexImageModels(rt, boxstate.RuntimeRunning, registry, platform, cfg.Name, cfg.Space)
	explicit := *cfg
	explicit.DataMounts = boxdata.Declarations{agentnpm.CodexDataFolder: boxdata.ReadOnly}
	for _, test := range []struct {
		name      string
		defaults  *inspectCodexDefaults
		image     *modelcatalog.ImageSelection
		imageNote string
		want      string
	}{
		{
			name: "prepared image without a catalog", defaults: &inspectCodexDefaults{Reason: "the installed Codex catalog is unavailable"},
			image: selection, imageNote: reason, want: "Catalog: run " + command,
		},
		{
			name: "active projection without a receipt", defaults: inspectCodexProjection(cfg, rt, registry),
			image: &modelcatalog.ImageSelection{CodexCatalog: true}, want: cfg.CodexRequirementsVerificationError().Error(),
		},
		{
			name: "same-mode owner change with the old projection running", defaults: inspectCodexProjection(&explicit, rt, registry),
			want: agentbox.ValidateCodexRequirementsDeclaration(&explicit).Error(),
		},
		{
			name: "unverified retained file needs allocation", defaults: inspectCodexProjection(cfg, &inspectRuntime{codexProjectionOccupied: true}, registry),
			want: "Could not verify the Codex requirements",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			err := writeInspectHuman(&out, inspectReport{ModelResolution: &inspectModelResolution{
				RequestedModel: cfg.Model, Image: test.image, ImageReason: test.imageNote, CodexDefaults: test.defaults,
			}})
			if err != nil || !strings.Contains(out.String(), test.want) || strings.Contains(out.String(), "agent update") {
				t.Fatalf("inspect did not show a usable repair: %v\n%s", err, out.String())
			}
		})
	}
	_, err := verifiedCodexProjection(cfg, rt.imageDigest, rt.containerID)
	if !errors.Is(err, errCodexProjectionUnavailable) || err.Error() != cfg.CodexRequirementsVerificationError().Error() {
		t.Fatalf("update did not refuse missing projection with the same remedy: %v", err)
	}
}

func TestInspectCodexPublishedDefaultsAndCurrentRequest(t *testing.T) {
	const child = "YOLOCTL_TEST_CODEX_INSPECT_PUBLICATION"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInspectCodexPublishedDefaultsAndCurrentRequest$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	store, _ := nativeTeamAdmissionFixture(t)
	image := "sha256:" + strings.Repeat("a", 64)
	for _, modern := range []bool{false, true} {
		for i, tc := range []struct {
			name, model, effort, nextModel, nextEffort, advice string
			native, clearNative, profile                       bool
		}{
			{name: "correct family", model: "ghost", nextModel: "gpt-6.2-sol", advice: "set a full model ID"},
			{name: "clear", model: "ghost", advice: "set a full model ID"},
			{name: "effort", model: "sol", effort: "medium", nextModel: "sol", nextEffort: "high", advice: "does not advertise effort"},
			{name: "native", model: "sol", effort: "high", nextModel: "sol", nextEffort: "high", native: true, clearNative: true, advice: "overrides the requested model and effort"},
			{name: "copied profile", profile: true, model: "sol", effort: "high", nextModel: "sol", nextEffort: "high", advice: "--model in the native agent arguments overrides the requested model and effort"},
			{name: "A/B", model: "sol", effort: "high", nextModel: "terra", nextEffort: "low"},
			{name: "clear verified A", model: "sol", effort: "high"},
		} {
			t.Run(fmt.Sprintf("modern=%t/%s", modern, tc.name), func(t *testing.T) {
				name := fmt.Sprintf("inspect-%t-%d", modern, i)
				cfg := &agentbox.Config{Name: name, Space: store.Space, Agent: "codex", Account: "fixture", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(name), Model: tc.model, Effort: tc.effort}
				var copyProfile *agentprofile.Profile
				if tc.profile {
					var err error
					copyProfile, err = agentprofile.Lookup("codex")
					if err != nil {
						t.Fatal(err)
					}
					copyProfile.Name = "copy-codex"
					copyProfile.DefaultArgs = append(copyProfile.DefaultArgs, "--model", "native-id")
					if err := copyProfile.Save(); err != nil {
						t.Fatal(err)
					}
					cfg.Agent = copyProfile.Name
				}
				if tc.native {
					cfg.AgentExtraArgs = []string{"--model", "o3"}
				}
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
				paths, _ := nativeCodexFiles(t, cfg, image)
				details := &container.Details{ImageID: image, ID: "run", Name: cfg.Name}
				// The modern branch's private installed-prompt witness is
				// exercised by agentbox's isolated projection tests. Use
				// the same real verified receipt for both report branches.
				modernReads := 0
				readInspectCodexTeamProjection = func(c *agentbox.Config, d *container.Details) (*agentbox.CodexProjection, error) {
					modernReads++
					return verifiedCodexProjection(c, d.ImageID, d.ID)
				}
				rt := &inspectRuntime{imageDigest: image, containerID: "run", codexProjection: true}
				if modern {
					rt.codexTeam = details
				}
				readInspectRuntime = func(context.Context, string, string, *inspectPolicy) (*inspectRuntime, string) { return rt, "" }
				report := func() (inspectReport, string, string) {
					r := buildInspectReport(t.Context(), cfg.Space, cfg.Name, boxstate.Box{Config: cfg, Runtime: boxstate.RuntimeStopped, Container: &container.Container{Name: cfg.Name}})
					var human bytes.Buffer
					if err := writeInspectHuman(&human, r); err != nil {
						t.Fatal(err)
					}
					raw, err := json.Marshal(r)
					if err != nil {
						t.Fatal(err)
					}
					return r, human.String(), string(raw)
				}
				r, human, raw := report()
				if r.ModelResolution == nil || r.ModelResolution.CodexDefaults == nil || tc.advice != "" && (!strings.Contains(human, tc.advice) || !strings.Contains(raw, tc.advice)) {
					t.Fatalf("initial advice %s\n%s", human, raw)
				}
				cfg.Model, cfg.Effort = tc.nextModel, tc.nextEffort
				if tc.profile {
					copyProfile.DefaultArgs = copyProfile.DefaultArgs[:len(copyProfile.DefaultArgs)-2]
					if err := copyProfile.Save(); err != nil {
						t.Fatal(err)
					}
				}
				if tc.clearNative {
					cfg.AgentExtraArgs = nil
				}
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
				data := make([]string, len(paths))
				infos := make([]os.FileInfo, len(paths))
				for j, path := range paths {
					data[j] = readManifest(t, path)
					var err error
					infos[j], err = os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
				}
				r, human, raw = report()
				if tc.advice != "" && (strings.Contains(human, tc.advice) || strings.Contains(raw, tc.advice)) {
					t.Fatalf("stale advice %s\n%s", human, raw)
				}
				if tc.name == "clear" {
					if r.ModelResolution != nil || strings.Contains(raw, "model_resolution") || strings.Contains(human, "Codex new-thread defaults") {
						t.Fatalf("clear: %s\n%s", human, raw)
					}
				} else {
					res := r.ModelResolution
					if res == nil || res.RequestedModel != tc.nextModel || res.RequestedEffort != tc.nextEffort || res.CodexDefaults == nil {
						t.Fatalf("request missing from %s", raw)
					}
					if (tc.name == "A/B" || tc.name == "clear verified A") && (res.CodexDefaults.Model != "gpt-6.2-sol" || res.CodexDefaults.Effort != "high" || res.CodexDefaults.Version != "0.175.0" || !strings.Contains(human, "gpt-6.2-sol")) {
						t.Fatal(human, raw)
					}
				}
				if modern && modernReads != 2 {
					t.Fatalf("modern report reads=%d", modernReads)
				}
				if tc.name == "clear" || tc.name == "clear verified A" {
					checkClearedModelReport(t, cfg, tc.name == "clear verified A")
				}
				for j, path := range paths {
					info, err := os.Stat(path)
					if err != nil || !os.SameFile(info, infos[j]) || readManifest(t, path) != data[j] {
						t.Fatalf("inspect touched %s", path)
					}
				}
			})
		}
	}
}

// Older receipts can retain the previously installed version even when the
// runtime catalog was lost at publication. Exercise the real catalog selection
// writer and both inspect routes before another launch publishes defaults.
func TestInspectCodexRecapturesPublishedDefaults(t *testing.T) {
	const child = "YOLOCTL_TEST_CODEX_INSPECT_RECAPTURE"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInspectCodexRecapturesPublishedDefaults$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	store, _ := nativeTeamAdmissionFixture(t)
	image := "sha256:" + strings.Repeat("a", 64)
	for _, modern := range []bool{false, true} {
		for i, tc := range []struct {
			name, model, effort         string
			unavailable, legacy, native bool
		}{
			{name: "legacy unavailable publication", model: "ghost", unavailable: true, legacy: true},
			{name: "current unavailable publication", model: "ghost", unavailable: true},
			{name: "request advice", model: "ghost"},
			{name: "native advice", model: "sol", effort: "high", native: true},
			{name: "published selection", model: "sol", effort: "high"},
		} {
			t.Run(fmt.Sprintf("modern=%t/%s", modern, tc.name), func(t *testing.T) {
				name := fmt.Sprintf("recapture-%t-%d", modern, i)
				cfg := &agentbox.Config{Name: name, Space: store.Space, Agent: "codex", Account: "fixture", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(name), Model: tc.model, Effort: tc.effort}
				if tc.native {
					cfg.AgentExtraArgs = []string{"--model", "o3"}
				}
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
				paths, models := nativeCodexFiles(t, cfg, image)
				registry := modelcatalog.Registry{Root: t.TempDir()}
				input := models.CodexInputs
				if err := registry.Save(image, models.Platform, modelcatalog.ImageModels{CodexVersion: models.CodexVersion, Codex: input.Catalog, CodexSystemRequirements: &input.SystemRequirements}); err != nil {
					t.Fatal(err)
				}
				old, err := agentbox.ReadCodexProjection(cfg)
				if err != nil || old == nil {
					t.Fatalf("fixture publication: %+v %v", old, err)
				}
				old.RuntimeUpdate = true
				old.ContainerID = "run"
				if tc.unavailable {
					// The receipt has the old schema: it names a previously
					// selected runtime table that is no longer present, and
					// keeps its version in the published Version field.
					lost, err := modelcatalog.NormalizeCodex([]byte(`{"models":[{"slug":"gpt-6.3-sol","visibility":"list"}]}`), "0.176.0", models.Platform)
					if err != nil {
						t.Fatal(err)
					}
					otherRegistry := modelcatalog.Registry{Root: t.TempDir()}
					old.RuntimeTable, err = otherRegistry.SaveCodexTable(lost)
					if err != nil {
						t.Fatal(err)
					}
					if tc.legacy {
						old.Version = lost.Version
					} else {
						old.Version = ""
					}
					old.Reason = cfg.CodexUpdateReason(*old, registry)
				} else {
					old.RuntimeTable, err = registry.SaveCodexTable(input.Catalog)
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := cfg.RestoreCodexUpdate(*old); err != nil {
					t.Fatal(err)
				}
				before := []string{readManifest(t, paths[0]), readManifest(t, paths[2])}
				infos := make([]os.FileInfo, 2)
				for j, path := range []string{paths[0], paths[2]} {
					infos[j], err = os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
				}
				unchanged := func() {
					t.Helper()
					for j, path := range []string{paths[0], paths[2]} {
						info, err := os.Stat(path)
						if err != nil || !os.SameFile(info, infos[j]) || readManifest(t, path) != before[j] {
							t.Fatalf("update replaced %s: %v", path, err)
						}
					}
				}
				oldRegistry, oldTeam, oldRuntime := readInspectCodexRegistry, readInspectCodexTeamProjection, readInspectRuntime
				t.Cleanup(func() {
					readInspectCodexRegistry, readInspectCodexTeamProjection, readInspectRuntime = oldRegistry, oldTeam, oldRuntime
				})
				readInspectCodexRegistry = func() (modelcatalog.Registry, error) { return registry, nil }
				modernReads := 0
				readInspectCodexTeamProjection = func(c *agentbox.Config, d *container.Details) (*agentbox.CodexProjection, error) {
					modernReads++
					// The native private-prompt witness is exercised by
					// agentbox; use its real receipt verification here.
					return verifiedCodexProjection(c, d.ImageID, d.ID)
				}
				rt := &inspectRuntime{imageDigest: image, containerID: "run", codexProjection: true}
				if modern {
					rt.codexTeam = &container.Details{ImageID: image, ID: "run", Name: cfg.Name}
				}
				readInspectRuntime = func(context.Context, string, string, *inspectPolicy) (*inspectRuntime, string) { return rt, "" }
				const updateCommand = "agent update codex"
				check := func(wantUpdate bool, wantReason string) {
					t.Helper()
					receipt := readManifest(t, paths[1])
					receiptInfo, err := os.Stat(paths[1])
					if err != nil {
						t.Fatal(err)
					}
					r := buildInspectReport(t.Context(), cfg.Space, cfg.Name, boxstate.Box{Config: cfg, Runtime: boxstate.RuntimeRunning, Container: &container.Container{Name: cfg.Name}})
					var human bytes.Buffer
					if err := writeInspectHuman(&human, r); err != nil {
						t.Fatal(err)
					}
					raw, err := json.Marshal(r)
					if err != nil {
						t.Fatal(err)
					}
					if r.ModelResolution == nil || r.ModelResolution.CodexDefaults == nil {
						t.Fatal(human.String(), string(raw))
					}
					var wire struct {
						ModelResolution *inspectModelResolution `json:"model_resolution"`
					}
					if err := json.Unmarshal(raw, &wire); err != nil || wire.ModelResolution == nil || wire.ModelResolution.CodexDefaults == nil {
						t.Fatalf("inspect JSON: %v %s", err, raw)
					}
					d := r.ModelResolution.CodexDefaults
					var publishedLine bytes.Buffer
					writeInspectModelValues(&publishedLine, "Codex new-thread defaults", old.Model, old.Effort, "", "", old.Version)
					if !strings.Contains(human.String(), publishedLine.String()) {
						t.Fatalf("published defaults missing in plain inspect: %s", human.String())
					}
					if *wire.ModelResolution.CodexDefaults != *d || d.Model != old.Model || d.Effort != old.Effort || d.Version != old.Version || d.Reason != wantReason ||
						strings.Contains(human.String(), updateCommand) != wantUpdate || strings.Contains(string(raw), updateCommand) != wantUpdate ||
						wantReason != "" && !strings.Contains(human.String(), wantReason) {
						t.Fatalf("published fields or advice changed: %+v\n%s\n%s", d, human.String(), raw)
					}
					unchanged()
					info, err := os.Stat(paths[1])
					if err != nil || !os.SameFile(info, receiptInfo) || readManifest(t, paths[1]) != receipt {
						t.Fatalf("inspect changed receipt: %v", err)
					}
				}
				check(tc.unavailable, old.Reason)
				captured, err := modelcatalog.NormalizeCodex([]byte(`{"models":[{"slug":"gpt-6.4-sol","visibility":"list"}]}`), "0.177.0", models.Platform)
				if err != nil {
					t.Fatal(err)
				}
				update := codexUpdateSteps{
					fingerprint: func() (string, error) { return "old", nil },
					verify:      func() error { return nil },
					publish:     func(table *modelcatalog.Catalog) error { return cfg.PublishCodexUpdate(*old, "run", table, registry) },
					install: func() error {
						invalid, err := agentbox.ReadCodexProjection(cfg)
						if err != nil || invalid.RuntimeTable != "" || !invalid.RuntimeUpdate {
							t.Fatalf("invalidation %+v %v", invalid, err)
						}
						check(true, cfg.CodexUpdateReason(*invalid, registry))
						return nil
					},
					capture: func() (*modelcatalog.Catalog, error) { return captured, nil },
				}
				if unavailable, err := update.run(t.Context()); err != nil || unavailable {
					t.Fatalf("recapture: %v unavailable=%t", err, unavailable)
				}
				current, err := agentbox.ReadCodexProjection(cfg)
				if err != nil || current.RuntimeTable == "" || current.RuntimeVersion != captured.Version || current.RequirementsSHA != old.RequirementsSHA || current.Model != old.Model || current.Effort != old.Effort || current.Version != old.Version || current.Reason != old.Reason || current.RequestedModel != old.RequestedModel || current.RequestedEffort != old.RequestedEffort || current.NativeOption != old.NativeOption || cfg.CodexUpdateReason(*current, registry) != "" {
					t.Fatalf("actual recapture receipt: %+v %v", current, err)
				}
				wantReason := old.Reason
				if tc.unavailable {
					wantReason = ""
				}
				check(false, wantReason)
				if modern && modernReads != 3 {
					t.Fatalf("modern proof reads=%d", modernReads)
				}
			})
		}
	}
}

func TestInspectPiModelResolution(t *testing.T) {
	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	for _, tc := range []struct {
		args   []string
		reason string
	}{
		{[]string{"--no-session", "--session-id", id}, ""},
		{[]string{"--session-id", id, "--no-session"}, ""},
		{[]string{"--session-id", id}, "yoloctl skipped the box model and effort because a native session option was supplied"},
		{[]string{"--models", "foo:high"}, "--models in the native agent arguments overrides the requested model and effort"},
		{[]string{"auth"}, "yoloctl skipped the box model and effort for this Pi command"},
	} {
		cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "pi", Account: "main", Model: "one/model-a", Effort: "high", AgentExtraArgs: tc.args}
		_, selection, err := resolveSessionArgv(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		// The declaration can change while the original holder is alive.
		cfg.Model, cfg.Effort = "saved-b", "low"
		box := boxstate.Box{Config: cfg, Session: boxstate.SessionInfo{ModelSelection: selection}, Conversation: &agentsession.Status{Provider: "pi", Observed: &agentsession.ObservedView{Generation: 7, Model: &agentsession.ObservedValueView{Value: "reported-c"}, Effort: &agentsession.ObservedValueView{Value: "medium"}}}}
		report := inspectReport{ModelResolution: buildInspectModelResolution(box)}
		data, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		var decoded struct {
			Resolution struct {
				Model    string `json:"requested_model"`
				Effort   string `json:"requested_effort"`
				Launch   map[string]string
				Observed inspectObservedModel
			} `json:"model_resolution"`
		}
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatal(err)
		}
		r := decoded.Resolution
		if r.Model != "saved-b" || r.Effort != "low" || r.Observed.Model == nil || r.Observed.Model.Value != "reported-c" || r.Observed.Effort == nil || r.Observed.Effort.Value != "medium" || r.Observed.Generation != 7 {
			t.Fatalf("mixed evidence %s", data)
		}
		var text bytes.Buffer
		if err := writeInspectHuman(&text, report); err != nil {
			t.Fatal(err)
		}
		launch := `  Launched: model "model-a", effort "high", provider "one", source "pi argv"`
		if tc.reason != "" {
			launch = "  Launch: " + tc.reason
			if len(r.Launch) != 1 || r.Launch["reason"] != tc.reason {
				t.Fatalf("bypass %s", data)
			}
		} else if len(r.Launch) != 4 || r.Launch["model"] != "model-a" || r.Launch["provider"] != "one" || r.Launch["effort"] != "high" || r.Launch["source"] != "pi argv" {
			t.Fatalf("submitted %s", data)
		}
		want := "Model resolution\n" + `  Requested: model "saved-b", effort "low"` + "\n" + launch + "\n" + `  Observed: model "reported-c", effort "medium"` + "\n"
		if !strings.Contains(text.String(), want) || strings.Count(text.String(), "  Launch") != 1 {
			t.Fatalf("inspect %q: %s", tc.args, &text)
		}
		var show bytes.Buffer
		if err := writeAgentboxShow(&show, &container.Details{Name: cfg.Name}, cfg.Space, landlockState{}, agentStateMount{}, agentboxShowMetadata{}, sessionStatus{}, &box); err != nil || !strings.Contains(show.String(), "Conversation: "+box.Conversation.Line()+"\n") || strings.Contains(show.String(), "model-a") || strings.Contains(show.String(), "saved-b") {
			t.Fatalf("show: %v %s", err, &show)
		}
	}
}

func TestInspectOpenCodeModelResolution(t *testing.T) {
	const missing = "yoloctl skipped the box effort. To request effort, use the full OpenCode model key in the form provider/model."
	const target = "yoloctl passed only the model. To request effort, select one enabled OpenCode agent, build or plan."
	for _, tc := range []struct {
		model, effort, source, submittedEffort, reason, launched string
		extra                                                    []string
	}{
		{"opus", "", "opencode argv", "", "", `  Launched: model "opus", source "opencode argv"`, nil},
		{"opus", "high", "opencode argv", "", missing, `  Launched: model "opus", source "opencode argv"`, nil},
		{"", "high", "", "", missing, "", nil},
		{"one/model-a", "high", "opencode argv and agent.build config", "high", "", `  Launched: model "one/model-a", effort "high", source "opencode argv and agent.build config"`, nil},
		{"one/model-a", "high", "opencode argv and agent.plan config", "high", "", `  Launched: model "one/model-a", effort "high", source "opencode argv and agent.plan config"`, []string{"--agent=plan"}},
		{"one/model-a", "high", "opencode argv", "", target, `  Launched: model "one/model-a", source "opencode argv"`, []string{"--agent=custom"}},
	} {
		cfg := &agentbox.Config{Name: "coder", Space: "work", Agent: "opencode", Model: tc.model, Effort: tc.effort, AgentExtraArgs: tc.extra}
		_, selection, err := resolveSessionArgv(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, reported := range []bool{false, true} {
			box := boxstate.Box{Config: cfg, Session: boxstate.SessionInfo{ModelSelection: selection}}
			if reported {
				box.Conversation = &agentsession.Status{Provider: "opencode", Observed: &agentsession.ObservedView{Generation: 7, Model: &agentsession.ObservedValueView{Value: "reported-c"}, Effort: &agentsession.ObservedValueView{Value: "low"}}}
			}
			report := inspectReport{ModelResolution: buildInspectModelResolution(box)}
			data, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			var decoded struct {
				Resolution struct {
					Model    string `json:"requested_model"`
					Effort   string `json:"requested_effort"`
					Launch   map[string]string
					Observed *inspectObservedModel
				} `json:"model_resolution"`
			}
			if err := json.Unmarshal(data, &decoded); err != nil {
				t.Fatal(err)
			}
			r := decoded.Resolution
			want := map[string]string{}
			for key, value := range map[string]string{"model": tc.model, "effort": tc.submittedEffort, "source": tc.source, "reason": tc.reason} {
				if value != "" {
					want[key] = value
				}
			}
			if !maps.Equal(r.Launch, want) || r.Model != cfg.Model || r.Effort != cfg.Effort || (r.Observed != nil) != reported {
				t.Fatalf("JSON %s want launch %+v", data, want)
			}
			if reported && (r.Observed.Model.Value != "reported-c" || r.Observed.Effort.Value != "low") {
				t.Fatalf("mixed observation: %s", data)
			}
			var human bytes.Buffer
			if err := writeInspectHuman(&human, report); err != nil {
				t.Fatal(err)
			}
			var launch bytes.Buffer
			if tc.reason != "" {
				fmt.Fprintf(&launch, "  Launch: %s\n", tc.reason)
			}
			if tc.launched != "" {
				fmt.Fprintln(&launch, tc.launched)
			}
			if !strings.Contains(human.String(), launch.String()) || tc.reason != "" && strings.Count(human.String(), tc.reason) != 1 || strings.Contains(human.String(), "  Launched:") != (tc.launched != "") || strings.Contains(human.String(), `Observed: model "reported-c", effort "low"`) != reported {
				t.Fatalf("plain inspect %s want %s", &human, &launch)
			}
		}
	}
}

func TestInspectLiveReportWithoutRequest(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, agent := range []string{"pi", "opencode", "claude", "agy"} {
		t.Run(agent, func(t *testing.T) {
			cfg := &agentbox.Config{Name: "inspect-" + agent, Space: "work", Agent: agent, Account: "fixture", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir("inspect-" + agent)}
			checkClearedModelReport(t, cfg, false)
		})
	}
}

// Exercise the same token comparison as the box resolver. Catalog advice
// must stay independent of whether the current launch has a report.
func checkClearedModelReport(t *testing.T, cfg *agentbox.Config, defaults bool) {
	t.Helper()
	p, err := agentprofile.Lookup(cfg.Agent)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("a", 32)
	for _, tc := range []struct {
		name  string
		live  bool
		token string
		gen   uint64
		want  string
	}{
		{"model", true, token, 2, `model "reported"`},
		{"effort", true, token, 2, `effort "high"`},
		{"version", true, token, 2, `version "1.2.3"`},
		{"other holder", true, strings.Repeat("b", 32), 2, ""},
		{"old generation", true, token, 1, ""},
		{"stopped", false, token, 2, ""},
		{"empty report", true, token, 2, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := agentsession.NewRecord(agentsession.Scope{BoxID: cfg.ID, Provider: cfg.Agent, Account: cfg.Account, IDFormat: p.Session.RecordIDFormat()})
			rec.LastGeneration = 2
			rec.Launch = &agentsession.Launch{Generation: 2, Kind: agentsession.KindLearn, State: agentsession.StateLaunched, Token: token}
			rec.Observed = &agentsession.Observed{Generation: tc.gen}
			switch tc.name {
			case "effort":
				rec.Observed.Effort = &agentsession.ObservedValue{Value: "high"}
			case "version":
				rec.Observed.Version = &agentsession.ObservedValue{Value: "1.2.3"}
			case "empty report":
			default:
				rec.Observed.Model = &agentsession.ObservedValue{Value: "reported"}
			}
			lock, err := agentsession.LockBox(cfg.Space, cfg.Name)
			if err != nil {
				t.Fatal(err)
			}
			err = agentsession.Save(lock, rec)
			lock.Release()
			if err != nil {
				t.Fatal(err)
			}
			state := agentsession.Describe(cfg, p, tc.live, tc.token)
			if state.LiveLaunch() != (tc.live && tc.token == token) || state.Observed == nil || state.Observed.Generation != tc.gen {
				t.Fatalf("invalid holder fixture: %+v", state)
			}
			b := boxstate.Box{Config: cfg, Conversation: state, Runtime: boxstate.RuntimeStopped}
			if tc.live {
				b.Runtime = boxstate.RuntimeRunning
			}
			if cfg.Agent == "codex" {
				b.Container = &container.Container{Name: cfg.Name}
			}
			r := buildInspectReport(t.Context(), cfg.Space, cfg.Name, b)
			var human bytes.Buffer
			if err := writeInspectHuman(&human, r); err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var data struct {
				Resolution map[string]json.RawMessage `json:"model_resolution"`
			}
			if err := json.Unmarshal(raw, &data); err != nil {
				t.Fatal(err)
			}
			m := data.Resolution
			if defaults {
				var d inspectCodexDefaults
				if err := json.Unmarshal(m["codex_defaults"], &d); err != nil || d.Reason != "" || d.Model != "gpt-6.2-sol" || d.Effort != "high" || !strings.Contains(human.String(), `Codex new-thread defaults: model "gpt-6.2-sol", effort "high"`) {
					t.Fatalf("defaults: %v %s", err, raw)
				}
				delete(m, "codex_defaults")
			}
			if tc.want != "" {
				var o inspectObservedModel
				if err := json.Unmarshal(m["observed"], &o); err != nil || o.Generation != 2 || !strings.Contains(human.String(), "  Observed: "+tc.want+"\n") || !bytes.Contains(m["observed"], []byte(`"value":`+strings.SplitN(tc.want, " ", 2)[1])) {
					t.Fatalf("report: %v %s\n%s", err, raw, &human)
				}
				delete(m, "observed")
			} else if strings.Contains(human.String(), "  Observed:") || !defaults && m != nil {
				t.Fatalf("unexpected report: %s\n%s", raw, &human)
			}
			if len(m) != 0 || strings.Contains(human.String(), "  Requested:") || strings.Contains(human.String(), "  Launch") || strings.Contains(human.String(), "  Catalog:") {
				t.Fatalf("invented settings: %s\n%s", raw, &human)
			}
		})
	}
}
