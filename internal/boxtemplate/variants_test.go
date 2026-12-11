package boxtemplate

import (
	"slices"
	"strings"
	"testing"
)

func TestTemplateVariantMergesPresentFields(t *testing.T) {
	_, variants, err := parseManifest([]byte(`
agent: codex
no_team_skill: true
privileged: true
role: architect
workdir: {mode: host, source: /project}
resources: {cpus: "4", memory: 2g}
agent_session: {resume: last}
features: [go, github]
capabilities: [fs.pty.allocate]
agent_extra_args: [--quiet, "--"]
env: {LEFT: left, BOTH: old}
feature_options: {go: {version: old, keep: "yes"}}
data_mounts: {state: rw}
variants:
  - name: work
    agent: claude
    no_team_skill: false
    privileged: false
    replace: [role, workdir, agent_session]
    workdir: {mode: ephemeral}
    resources: {memory: 4g}
    features: [github, cargo]
    capabilities: [fs.pty.allocate, network.github]
    agent_extra_args: ["keep spaces", --quiet]
    env: {RIGHT: right, BOTH: new}
    feature_options: {go: {version: new}}
    data_mounts: {artifacts: ro}
`))
	if err != nil {
		t.Fatal(err)
	}
	v := variants[0]
	s := v.Settings
	if len(v.Warnings) != 0 || !s.Has("privileged") || s.Privileged || s.NoTeamSkill || s.Role != "" || s.AgentSession != nil ||
		s.Agent != "claude" || s.Workdir.Mode != "ephemeral" || s.Workdir.Source != "" || s.Resources.CPUs != "4" || s.Resources.Memory != "4g" ||
		!slices.Equal(s.Features, []string{"go", "github", "cargo"}) ||
		!slices.Equal(s.Capabilities, []string{"fs.pty.allocate", "network.github"}) ||
		!slices.Equal(s.AgentExtraArgs, []string{"--quiet", "--", "keep spaces", "--quiet"}) ||
		len(s.Env) != 3 || len(s.DataMounts) != 2 || s.FeatureOptions["go"]["version"] != "new" || s.FeatureOptions["go"]["keep"] != "yes" {
		t.Fatalf("unexpected merged variant: %+v", v)
	}
	if v.Origins["privileged"] != "variant work" || v.Origins["role"] != "replace" || v.Origins["features"] != "merged" ||
		!slices.Equal(v.FeatureOrigins["github"], []string{"template", "variant work"}) {
		t.Fatalf("incorrect origins: %+v", v)
	}
}

func TestTemplateVariantWarningsAndReplace(t *testing.T) {
	const primary = `
agent: none
mounts: [{source: /srv/a, target: /data}]
ports: [{published: 8080, target: 8080}, {published: 53, target: 53}]
secret_injection: [{secret: PERSONAL_OPENAI_KEY, env: OPENAI_API_KEY}]
session_command: [npm, start]
variants:
  - name: work
    mounts: [{source: /srv/b, target: /data, read_only: true}]
    ports: [{published: 9090, target: 8080}, {published: 53, target: 53}, {published: 53, target: 53, protocol: udp}]
    secret_injection: [{secret: WORK_OPENAI_KEY, env: OPENAI_API_KEY}]
    session_command: [npm, run, dev]
`
	_, variants, err := parseManifest([]byte(primary))
	if err != nil {
		t.Fatal(err)
	}
	v := variants[0]
	want := []string{
		`variant "work" overrides the template's session_command (npm start → npm run dev)`,
		`variant "work" overrides the template's mount at /data (/srv/a → /srv/b read-only)`,
		`variant "work" overrides the template's box port 8080/tcp (published 8080 → published 9090)`,
		`variant "work" overrides the template's secret for OPENAI_API_KEY (PERSONAL_OPENAI_KEY → WORK_OPENAI_KEY)`,
	}
	if !slices.Equal(v.Warnings, want) || len(v.Settings.Ports) != 3 || v.Settings.Ports[0].Target != 53 {
		t.Fatalf("incorrect warning or list merge: %+v", v)
	}
	withReplace := strings.Replace(primary, "  - name: work\n", "  - name: work\n    replace: [mounts, ports, secret_injection, session_command]\n", 1)
	_, variants, err = parseManifest([]byte(withReplace))
	if err != nil || len(variants[0].Warnings) != 0 || variants[0].Origins["mounts"] != "replace" {
		t.Fatalf("explicit replacement warned: %+v, %v", variants, err)
	}
}

func TestTemplateVariantRetainsDistinctListeners(t *testing.T) {
	const original = "{published: 18080, target: 8080}"
	const other = "{published: 28080, target: 8080, protocol: tcp}"
	const manifest = "agent: none\nports: [" + original + "]\nvariants:\n  - name: work\n    ports: ["
	for _, mappings := range []string{other + ", " + other + ", " + original, original + ", " + other + ", " + other} {
		t.Run(mappings, func(t *testing.T) {
			_, variants, err := parseManifest([]byte(manifest + mappings + "]\n"))
			if err != nil {
				t.Fatal(err)
			}
			v := variants[0]
			if ports := v.Settings.Ports; len(ports) != 2 || ports[0].Published != 18080 || ports[1].Published != 28080 {
				t.Fatalf("want two distinct published listeners, got %+v", ports)
			}
			want := `variant "work" overrides the template's box port 8080/tcp (published 18080 → published 28080)`
			if !slices.Equal(v.Warnings, []string{want}) {
				t.Fatalf("want one override warning, got %v", v.Warnings)
			}
		})
	}
	unchanged := strings.Replace(manifest, "ports: ["+original+"]", "ports: ["+original+", "+other+"]", 1)
	_, variants, err := parseManifest([]byte(unchanged + other + ", " + original + "]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if v := variants[0]; len(v.Warnings) != 0 || len(v.Settings.Ports) != 2 {
		t.Fatalf("repeated mappings should merge without warnings: %+v", v)
	}
}

func TestTemplateVariantRefusals(t *testing.T) {
	for _, test := range []struct{ raw, error string }{
		{"agent: claude\nvariants: [{name: shell, agent: none}]", `the template names claude and variant "shell" names none; a template cannot mix agents and agentless: use separate templates`},
		{"variants: [{name: work}]", `variant "work" names no agent and the template names none; add agent to the variant or to the template`},
		{"variants: [{name: work, variants: []}]", `variant "work" has variants of its own; move them into the template's variants list`},
		{"variants: [{agent: claude}]", "variant number 1 has no name; give it one"},
		{"agent: none\nvariants: [{name: work}, {name: work}]", `two variants are named "work"; rename one`},
		{"variants: [{name: work, replace: [imag]}]", `variant "work" lists "imag" in replace, which is not a template field; correct or remove it`},
		{"agent: none\nvariants: [{name: work, read_only: false}]", "variant \"work\": remove read_only"},
		{"agent: none\nread_only: false", "remove read_only"},
		{"agent: none\nworkdir: {mode: host, source: /srv}\nvariants: [{name: work, workdir: {mode: ephemeral}}]", `variant "work": an ephemeral template workdir cannot name a source path`},
	} {
		if _, _, err := parseManifest([]byte(test.raw)); err == nil || !strings.Contains(err.Error(), test.error) {
			t.Errorf("%s\ngot %v, want %q", test.raw, err, test.error)
		}
	}
}
