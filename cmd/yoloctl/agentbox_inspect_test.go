package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentnpm"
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
			name: "active projection without a receipt", defaults: inspectCodexProjection(cfg, rt),
			image: &modelcatalog.ImageSelection{CodexCatalog: true}, want: cfg.CodexRequirementsVerificationError().Error(),
		},
		{
			name: "same-mode owner change with the old projection running", defaults: inspectCodexProjection(&explicit, rt),
			want: agentbox.ValidateCodexRequirementsDeclaration(&explicit).Error(),
		},
		{
			name: "unverified retained file needs allocation", defaults: inspectCodexProjection(cfg, &inspectRuntime{codexProjectionOccupied: true}),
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
			native, clearNative, capture                       bool
		}{
			{name: "correct family", model: "ghost", nextModel: "gpt-6.2-sol", advice: "set a full model ID"},
			{name: "clear", model: "ghost", advice: "set a full model ID"},
			{name: "effort", model: "sol", effort: "medium", nextModel: "sol", nextEffort: "high", advice: "does not advertise effort"},
			{name: "native", model: "sol", effort: "high", nextModel: "sol", nextEffort: "high", native: true, clearNative: true, advice: "overrides the requested model and effort"},
			{name: "A/B", model: "sol", effort: "high", nextModel: "terra", nextEffort: "low"},
			{name: "clear verified A", model: "sol", effort: "high"},
			{name: "capture", model: "ghost", nextModel: "terra", advice: "set a full model ID", capture: true},
		} {
			t.Run(fmt.Sprintf("modern=%t/%s", modern, tc.name), func(t *testing.T) {
				name := fmt.Sprintf("inspect-%t-%d", modern, i)
				cfg := &agentbox.Config{Name: name, Space: store.Space, Agent: "codex", Account: "fixture", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(name), Model: tc.model, Effort: tc.effort}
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
				if tc.clearNative {
					cfg.AgentExtraArgs = nil
				}
				if err := cfg.Save(); err != nil {
					t.Fatal(err)
				}
				if tc.capture {
					state, err := agentbox.ReadCodexProjection(cfg)
					if err != nil {
						t.Fatal(err)
					}
					state.RuntimeUpdate = true
					state.ContainerID = "run"
					if err := cfg.RestoreCodexUpdate(*state); err != nil {
						t.Fatal(err)
					}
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
					if tc.capture && (!strings.Contains(human, "agent update codex") || !strings.Contains(raw, "agent update codex")) {
						t.Fatal(human, raw)
					}
				}
				if tc.capture {
					// An unavailable-catalog launch published the update
					// remedy. Capture subsequently selects a verified new
					// table but has no reason to replace that publication.
					state, err := agentbox.ReadCodexProjection(cfg)
					if err != nil {
						t.Fatal(err)
					}
					state.Version = ""
					state.RequestedModel = cfg.Model
					state.RequestedEffort = cfg.Effort
					state.Reason = cfg.CodexUpdateReason(*state)
					state.RuntimeTable = "fixture-recaptured"
					state.RuntimeVersion = "0.176.0"
					if err := cfg.RestoreCodexUpdate(*state); err != nil {
						t.Fatal(err)
					}
					readInspectCodexUpdateReason = func(_ *agentbox.Config, selection agentbox.CodexProjection) string {
						if selection.RuntimeTable != "fixture-recaptured" || selection.RuntimeVersion != "0.176.0" {
							t.Fatalf("recapture selection %+v", selection)
						}
						// The actual registry verification and selected
						// runtime version are exercised in agentbox.
						return ""
					}
					recaptured, human, raw := report()
					readInspectCodexUpdateReason = (*agentbox.Config).CodexUpdateReason
					if recaptured.ModelResolution.CodexDefaults.Reason != "" || strings.Contains(human, "agent update codex") || strings.Contains(raw, "agent update codex") {
						t.Fatalf("recapture retained advice: %s\n%s", human, raw)
					}
					// Restore the preceding fixture receipt for its inode
					// comparison below only by taking the new snapshot.
					data[1] = readManifest(t, paths[1])
					infos[1], err = os.Stat(paths[1])
					if err != nil {
						t.Fatal(err)
					}
				}
				wantReads := 2
				if tc.capture {
					wantReads++
				}
				if modern && modernReads != wantReads {
					t.Fatalf("modern report reads=%d", modernReads)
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
