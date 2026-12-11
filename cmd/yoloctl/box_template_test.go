package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/account"
	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

func TestBoxTemplatePreviewAndApplyUsesOneResolver(t *testing.T) {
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
	dir := filepath.Join(root, boxtemplate.TemplateCatalog, "reviewer")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, boxtemplate.ManifestFile)
	write := func(path, raw string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Use an unselected OCI reference to exercise the origin contract offline.
	write(manifest, `agent: none
openshell_helper: rust
workdir: {mode: ephemeral}
role: /workdir/reviewer
ports: [{published: 8080, target: 8080}]
env: {KEEP: template, REPLACE: template, CLEAR: template}
feature_options: {"ghcr.io/devcontainers/features/go:1": {version: "1.25", keep: "yes"}}
triggers: [{name: check-peer, on: box.started, run: {command: [box, show, peer]}}]
variants:
  - name: scoped
    role: /workdir/scoped
    feature_options: {"ghcr.io/devcontainers/features/go:1": {version: "1.26"}}
  - name: clean
    replace: [feature_options]
    feature_options: {"ghcr.io/devcontainers/features/go:1": {version: "1.26"}}
`)
	recipeDir := filepath.Join(root, recipe.Catalog)
	if err := os.MkdirAll(recipeDir, 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(recipeDir, "preview-fixture.yaml"),
		"version: 1\ninputs: {target: {required: true}}\nsteps: [{stop: {outcome: ok}}]\n")

	var method string
	savedTarget := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = savedTarget })
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "default", DiskID: space.AccountDiskID,
			Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				method = req.Method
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
	base := []string{"box", "create", "ivy", "--template", "user/reviewer", "--manifest-only", "--read-only=false", "--port=", "--env", "REPLACE=flag", "--env", "ADDED=a=b", "--env", "CLEAR="}
	run := func(extra ...string) (templatePreview, error) {
		t.Helper()
		out, _, err := execCmd(t, newClientRootCmd(), "", append(slices.Clone(base), extra...)...)
		var preview templatePreview
		if out != "" {
			if decodeErr := json.Unmarshal([]byte(out), &preview); decodeErr != nil {
				t.Fatalf("preview %q: %v", out, decodeErr)
			}
		}
		return preview, err
	}
	preview, err := run("--preview", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if method != templatePreviewMethod || controllerOperations[method].Mutates || preview.Digest == "" ||
		!preview.ManifestOnly || !preview.Workdir.Writable || preview.Role != "/workdir/reviewer" ||
		preview.Origins["port"] != "override" {
		t.Fatalf("incorrect preview route or overrides: %s %+v", method, preview)
	}
	cleared, err := run("--preview", "--json", "--triggers=[]")
	if err != nil || len(preview.Triggers) != 1 || len(cleared.Triggers) != 0 ||
		cleared.Origins["triggers"] != "override" || cleared.Digest == preview.Digest {
		t.Fatalf("template trigger override: inherited=%+v cleared=%+v err=%v", preview.Triggers, cleared.Triggers, err)
	}
	rawPreview, err := json.Marshal(preview)
	if err != nil {
		t.Fatal(err)
	}
	dialog, err := templatePreviewLines(rawPreview)
	if err != nil || preview.Operator || !slices.Contains(dialog.Lines, chatui.PreviewLine{Label: "Trigger authority", Value: standingTriggerGrant}) {
		t.Fatalf("standing grant absent from ordinary preview: %+v, %v", dialog, err)
	}
	for _, pair := range [][2]string{
		{`[{name: check, on: box.started, when: {box.name: "a"}, run: {command: [box, show, peer]}}]`,
			`[{name: check, on: box.started, when: {box.name: "b"}, run: {command: [box, show, peer]}}]`},
		{`[{name: check, on: box.started, run: {recipe: preview-fixture, inputs: {target: "literal"}}}]`,
			`[{name: check, on: box.started, run: {recipe: preview-fixture, inputs: {target: {from: box.name}}}}]`},
		{`[{name: check, on: box.started, run: {command: [box, exec, peer, --, echo, "two words", "tail"]}}]`,
			`[{name: check, on: box.started, run: {command: [box, exec, peer, --, echo, "two", "words tail"]}}]`},
	} {
		var rendered [2]string
		var digests [2]string
		for i, list := range pair {
			result, err := run("--preview", "--json", "--triggers="+list)
			if err != nil {
				t.Fatal(err)
			}
			digests[i] = result.Digest
			raw, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			d, err := templatePreviewLines(raw)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range d.Lines {
				if line.Label == "Trigger" {
					rendered[i] = line.Value
				}
			}
		}
		if rendered[0] == rendered[1] || rendered[0] == "" || rendered[1] == "" || digests[0] == digests[1] {
			t.Fatalf("changed trigger hidden from preview: values=%v digests=%v", rendered, digests)
		}
	}
	if preview.OpenShellHelper == nil || *preview.OpenShellHelper != "rust" || preview.Origins["openshell-helper"] != "template" {
		t.Fatal("template lost its helper selection")
	}
	named, err := run("--preview", "--json", "--variant", "scoped")
	if err != nil || named.Template.Variant != "scoped" || named.Role != "/workdir/scoped" ||
		named.Origins["role"] != "variant scoped" || len(named.Triggers) != 1 || named.Digest == preview.Digest {
		t.Fatalf("named variant preview: %+v, %v", named, err)
	}
	clean, err := run("--preview", "--json", "--variant", "clean")
	if err != nil || preview.Origins["feature-option"] != "template" ||
		named.Origins["feature-option"] != "merged" || clean.Origins["feature-option"] != "replace" {
		t.Fatalf("feature option origins: default %q, merged %q, replaced %q, error %v",
			preview.Origins["feature-option"], named.Origins["feature-option"], clean.Origins["feature-option"], err)
	}
	override, err := run("--preview", "--json", "--openshell-helper=go")
	if err != nil || override.OpenShellHelper == nil || *override.OpenShellHelper != "go" || override.Origins["openshell-helper"] != "override" || override.Digest == preview.Digest {
		t.Fatal("helper override lost on controller preview", err)
	}
	for _, tc := range []struct {
		preview       templatePreview
		value, origin string
	}{{preview, "rust", "template"}, {override, "go", "override"}} {
		raw, err := json.Marshal(tc.preview)
		if err != nil {
			t.Fatal(err)
		}
		dialog, err := templatePreviewLines(raw)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(dialog.Lines, chatui.PreviewLine{Label: "OpenShell helper", Value: tc.value, Origin: tc.origin}) {
			t.Fatalf("confirmation omitted %s from %s: %+v", tc.value, tc.origin, dialog.Lines)
		}
	}
	// The confirmation includes the effective default, while the template
	// and declaration stay eligible for a future change in that default.
	original, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	write(manifest, strings.Replace(string(original), "openshell_helper: rust\n", "", 1))
	implicit, err := run("--preview", "--json")
	if err != nil || implicit.OpenShellHelper == nil || *implicit.OpenShellHelper != "rust" || implicit.Origins["openshell-helper"] != "default" {
		t.Fatalf("default missing from reviewed preview: %+v, %v", implicit, err)
	}
	write(manifest, string(original))
	assertAbsent := func() {
		t.Helper()
		if _, err := agentbox.Load("default", "ivy"); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("read-only or stale request wrote a declaration: %v", err)
		}
	}
	assertAbsent()
	write(manifest, strings.Replace(string(original), "/workdir/reviewer", "/workdir/new-reviewer", 1))
	fresh, err := run("--expect-preview", preview.Digest)
	if err == nil || !strings.Contains(err.Error(), "preview changed") || fresh.Digest == "" || fresh.Digest == preview.Digest {
		t.Fatalf("stale apply: preview=%+v error=%v", fresh, err)
	}
	assertAbsent()
	if _, err := run("--expect-preview", fresh.Digest); err != nil {
		t.Fatal(err)
	}
	cfg, err := agentbox.Load("default", "ivy")
	if err != nil || cfg.OpenShellHelper == nil || *cfg.OpenShellHelper != "rust" || len(cfg.Ports) != 0 || len(cfg.Triggers) != 1 || !cfg.WorkdirWritable() || cfg.Role != "/workdir/new-reviewer" || cfg.Template == nil || cfg.Template.Reference != "user/reviewer" {
		t.Fatalf("applied config differs from review: %+v (%v)", cfg, err)
	}
	wantEnv := map[string]string{"KEEP": "template", "REPLACE": "flag", "ADDED": "a=b", "CLEAR": ""}
	for key, want := range wantEnv {
		if got, ok := cfg.Env[key]; !ok || got.Literal != want {
			t.Errorf("saved env[%q] = %q (present %t), want %q", key, got.Literal, ok, want)
		}
	}
	if method != "box.create" {
		t.Fatalf("apply used %s", method)
	}
	base[2] = "scoped"
	named, err = run("--preview", "--json", "--variant", "scoped")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run("--expect-preview", named.Digest); err == nil || !strings.Contains(err.Error(), "preview changed") {
		t.Fatalf("applying without the reviewed variant should refuse: %v", err)
	}
	if _, err := run("--expect-preview", named.Digest, "--variant", "scoped"); err != nil {
		t.Fatal(err)
	}
	cfg, err = agentbox.Load("default", "scoped")
	if err != nil || cfg.Template == nil || cfg.Template.Variant != "scoped" || cfg.Role != "/workdir/scoped" {
		t.Fatalf("applied variant: %+v, %v", cfg, err)
	}
	base[2] = "implicit"
	write(manifest, strings.Replace(string(original), "openshell_helper: rust\n", "", 1))
	implicit, err = run("--preview", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run("--expect-preview", implicit.Digest); err != nil {
		t.Fatal(err)
	}
	cfg, err = agentbox.Load("default", "implicit")
	if err != nil || cfg.OpenShellHelper != nil {
		t.Fatalf("template apply materialized an omitted selector: %+v, %v", cfg, err)
	}
}

func TestTemplatePreviewRouteCannotDispatchCreate(t *testing.T) {
	req := controller.Request{ID: "preview-fixture-request", Method: templatePreviewMethod, Space: "default", Args: []string{"ivy"}, Dash: -1,
		Flags: map[string][]string{"template": {"architect"}, "expect-preview": {"stale"}}}
	for _, values := range [][]string{nil, {"false"}, {"true", "false"}} {
		req.Flags["preview"] = values
		if _, err := controllerCommandArgs(newRootCmd(), req); err == nil {
			t.Fatalf("read-only route accepted create flags: %v", values)
		}
	}
}

func TestTemplatePreviewDoesNotOfferVMRecreation(t *testing.T) {
	cmd := newClientRootCmd()
	create, _, err := cmd.Find([]string{"box", "create"})
	if err != nil {
		t.Fatal(err)
	}
	if !commandNeedsVMCompatibility(create) {
		t.Fatal("ordinary create lost its compatibility preflight")
	}
	if err := create.Flags().Set("template", "architect"); err != nil {
		t.Fatal(err)
	}
	if commandNeedsVMCompatibility(create) {
		t.Fatal("a bound template request can offer VM replacement before validating its preview")
	}
}

// box create resolves --template in the controller, from the space's catalog:
// its completion asks the controller, which lists that catalog's references
// for the prefix and offers no file names.
func TestBoxCreateTemplateCompletionAsksTheSpaceCatalog(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, boxtemplate.TemplateCatalog, "reviewer")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, boxtemplate.ManifestFile), []byte("agent: none\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]string{
		"arch":    {"architect"},
		"user/re": {"user/reviewer"},
		"user/x":  nil,
	}
	// The controller's side: its completion worker finds the flag's completer.
	for prefix, want := range cases {
		payload, err := json.Marshal(completionRequest{Command: "box create", Flag: "template", Prefix: prefix})
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := runControllerCompletionInto(t.Context(), controller.Principal{}, controller.Request{Space: "work", Payload: payload}, &out); err != nil {
			t.Fatalf("controller completion of --template %q: %v", prefix, err)
		}
		var result completionResult
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(result.Values, want) || result.Directive != cobra.ShellCompDirectiveNoFileComp {
			t.Fatalf("controller completion of --template %q = %v (%v), want %v", prefix, result.Values, result.Directive, want)
		}
	}
	// The host's side: box create asks the space's controller.
	savedTarget := selectCompletionTarget
	t.Cleanup(func() { selectCompletionTarget = savedTarget })
	calls := 0
	selectCompletionTarget = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "work", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
			calls++
			return runControllerCompletionInto(ctx, controller.Principal{}, req, streams.Out)
		}}, nil
	}
	for prefix, want := range cases {
		cli := newClientRootCmd()
		var out bytes.Buffer
		cli.SetOut(&out)
		cli.SetErr(io.Discard)
		cli.SetArgs([]string{"__complete", "box", "create", "coder", "--space", "work", "--template", prefix})
		if err := cli.ExecuteContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		expect := strings.Join(append(slices.Clone(want), fmt.Sprintf(":%d", cobra.ShellCompDirectiveNoFileComp)), "\n") + "\n"
		if out.String() != expect {
			t.Fatalf("box create --template %q completion = %q, want %q", prefix, out.String(), expect)
		}
	}
	if calls != len(cases) {
		t.Fatalf("host completion asked the controller %d times, want %d", calls, len(cases))
	}
}

func TestBoxTemplateCompletionUsesHostCatalog(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, boxtemplate.TemplateCatalog, "reviewer")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, boxtemplate.ManifestFile), []byte("agent: none\n"), 0600); err != nil {
		t.Fatal(err)
	}
	savedTarget := selectCompletionTarget
	t.Cleanup(func() { selectCompletionTarget = savedTarget })
	selectCompletionTarget = func(context.Context, *cobra.Command) (controllerTarget, error) {
		t.Fatal("host catalog completion contacted a controller")
		return controllerTarget{}, nil
	}
	for _, action := range []string{"show", "copy"} {
		cmd := findByPath(newClientRootCmd(), "box", "template", action)
		for prefix, want := range map[string][]string{
			"arch":    {"architect"},
			"user/re": {"user/reviewer"},
		} {
			got, directive := cmd.ValidArgsFunction(cmd, nil, prefix)
			if !slices.Equal(got, want) || directive != cobra.ShellCompDirectiveNoFileComp {
				t.Fatalf("%s %q completion = %v (%v), want %v", action, prefix, got, directive, want)
			}
		}
		got, directive := cmd.ValidArgsFunction(cmd, []string{"user/reviewer"}, "")
		if len(got) > 0 || directive != cobra.ShellCompDirectiveNoFileComp {
			t.Fatalf("%s offered completion after its catalog reference: %v (%v)", action, got, directive)
		}
	}
}

func TestTemplateVariantSelectionWithAccountOverride(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root, err := layout.ConfigRoot()
	if err != nil {
		t.Fatal(err)
	}
	const space = "work"
	if err := account.New(space, "ready").Save(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, boxtemplate.TemplateCatalog, "worker")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	manifest := `
agent: claude
account: missing
variants:
  - name: codex
    agent: codex
    account: ready
  - name: claude
    account: ready
`
	if err := os.WriteFile(filepath.Join(dir, boxtemplate.ManifestFile), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := boxtemplate.Load(root, "user/worker")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, pick, account, selected, failure string
		skipped                                int
	}{
		{name: "first available", selected: "codex", skipped: 1},
		{name: "named", pick: "claude", selected: "claude"},
		{name: "flag makes default available", account: "ready"},
		{name: "unknown", pick: "missing", failure: "its variants are: codex, claude"},
		{name: "explicit unavailable", pick: "codex", account: "absent", failure: `account "absent" does not exist`},
		{name: "none available", account: "absent", failure: "variant claude:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cmd := newAgentboxCreateCmd()
			opts := &agentboxCreateOptions{Space: space}
			if test.account != "" {
				if err := cmd.Flags().Set("account", test.account); err != nil {
					t.Fatal(err)
				}
				opts.Account = test.account
			}
			choice, skipped, err := selectTemplateVariant(cmd, opts, source, test.pick)
			if test.failure != "" {
				if err == nil || !strings.Contains(err.Error(), test.failure) {
					t.Fatalf("selection: %v, want %q", err, test.failure)
				}
			} else if err != nil || choice.Name != test.selected || len(skipped) != test.skipped {
				t.Fatalf("selection: %q, skipped=%+v, err=%v", choice.Name, skipped, err)
			}
		})
	}
	cmd := newAgentboxCreateCmd()
	if err := cmd.Flags().Set("template", "user/worker"); err != nil {
		t.Fatal(err)
	}
	names, _ := completeTemplateVariants(cmd, nil, "co")
	if !slices.Equal(names, []string{"codex"}) {
		t.Fatalf("variant completions: %v", names)
	}
}

func TestBoxTemplateListAliasAndBareCopy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	stubOperatorClient(t, nil)
	list := func(action string) string {
		t.Helper()
		out, _, err := execCmd(t, newClientRootCmd(), "", "box", "template", action, "--json", "--space", "work")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if full, alias := list("list"), list("ls"); full != alias || !strings.Contains(alias, `"architect"`) {
		t.Fatalf("list %q, alias %q", full, alias)
	}
	out, _, err := execCmd(t, newClientRootCmd(), "", "__complete", "box", "template", "ls", "--j")
	if err != nil || !strings.Contains(out, "--json") {
		t.Fatalf("flag completion through ls: %q, %v", out, err)
	}
	shown, _, err := execCmd(t, newClientRootCmd(), "", "box", "template", "show", "manager")
	if err != nil || !strings.Contains(shown, "role: manager") {
		t.Fatalf("show by bare name: %q, %v", shown, err)
	}
	copied, _, err := execCmd(t, newClientRootCmd(), "", "box", "template", "copy", "manager", "manager")
	if err != nil || strings.TrimSpace(copied) != "user/manager" {
		t.Fatalf("copy by bare name: %q, %v", copied, err)
	}
	showCopy, _, err := execCmd(t, newClientRootCmd(), "", "box", "template", "show", "user/manager")
	if err != nil || showCopy != shown {
		t.Fatalf("show user copy: %q, %v", showCopy, err)
	}
}

func TestBuiltinRoleTemplateCreateUsesReviewedSettings(t *testing.T) {
	fakeLima(t)
	stubStoppedSpaceResolver(t)
	space, err := spaceconfig.New("default", canonicalTempDir(t), "shared")
	if err != nil {
		t.Fatal(err)
	}
	if err := space.Save(); err != nil {
		t.Fatal(err)
	}
	if err := account.New("default", "shared").Save(); err != nil {
		t.Fatal(err)
	}
	base := func(name, role string) []string {
		return []string{"box", "create", name, "--manifest-only", "--template", role}
	}
	preview := func(root *cobra.Command, flags []string, extra ...string) templatePreview {
		t.Helper()
		args := slices.Concat(flags, []string{"--preview", "--json"}, extra)
		out, _, err := execCmd(t, root, "", args...)
		if err != nil {
			t.Fatal(err)
		}
		var p templatePreview
		if err := json.Unmarshal([]byte(out), &p); err != nil {
			t.Fatalf("preview %q: %v", out, err)
		}
		return p
	}
	for _, role := range []string{"manager", "coordinator"} {
		flags := base(role, role)
		p := preview(newRootCmd(), flags)
		if !p.Operator || p.Privileged || p.Role != role || p.Agent != "claude" ||
			p.Model != "opus" || p.Effort != "medium" || p.Account != "shared" ||
			p.Template.Reference != role || p.Template.Variant != "" || p.Workdir.Mode != "host" ||
			p.Network.Mode != "open" {
			t.Fatalf("preview for %s: %+v", role, p)
		}
		narrow := preview(newRootCmd(), flags, "--unconfined-network=false", "--features", "yolo.chat.skill")
		if narrow.Operator || narrow.Network.Mode == p.Network.Mode || narrow.Digest == p.Digest {
			t.Fatalf("overrides did not narrow the reviewed grants: %+v", narrow)
		}
		if _, _, err := execCmd(t, newRootCmd(), "", append(flags, "--expect-preview", p.Digest)...); err != nil {
			t.Fatal(err)
		}
		cfg, err := agentbox.Load("default", role)
		if err != nil || cfg.Role != role || cfg.Template == nil || cfg.Template.Reference != role ||
			cfg.Model != p.Model || cfg.Effort != p.Effort || !cfg.UnconfinedNetwork || !slices.Contains(cfg.Features, "yolo.space.operator") {
			t.Fatalf("saved template: %+v, %v", cfg, err)
		}
	}
	p := preview(newRootCmd(), base("coder", "dev"), "--variant", "sol", "--role", "manager")
	if p.Model != "sol" || p.Effort != "xhigh" || p.Agent != "codex" || p.Operator || p.Role != "manager" || p.Template.Variant != "sol" ||
		!slices.ContainsFunc(p.Capabilities, func(cap inspectEffectiveCap) bool { return cap.Name == "fs.pty.allocate" }) {
		t.Fatalf("named variant or role-only selection changed policy: %+v", p)
	}
	// The transport stands in for a live operator bind. The worker still
	// uses the requesting principal and the shared command definitions.
	savedRevalidate := revalidateOperatorFn
	t.Cleanup(func() { revalidateOperatorFn = savedRevalidate })
	revalidateOperatorFn = func(ctx context.Context) error {
		if currentControllerPrincipal(ctx) != testOperator {
			t.Fatal("worker lost the operator principal")
		}
		return nil
	}
	stubOperatorClient(t, &controller.OperatorClient{Space: "default", Generation: "fixture"})
	savedTarget := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = savedTarget })
	var method string
	controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "default", DiskID: space.AccountDiskID,
			Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				method = req.Method
				req.Flags["space"] = []string{req.Space}
				worker := newRootCmd()
				args, err := controllerCommandArgs(worker, req)
				if err != nil {
					return err
				}
				worker.SetArgs(args)
				worker.SetOut(streams.Out)
				worker.SetErr(streams.Err)
				return worker.ExecuteContext(withControllerPrincipal(ctx, testOperator))
			}}, nil
	}
	operatorPreview := preview(newClientRootCmd(), base("coder", "dev"), "--variant", "sol", "--role", "manager")
	if method != templatePreviewMethod || operatorPreview.Digest != p.Digest {
		t.Fatalf("in-box route %s reviewed a different declaration: %+v", method, operatorPreview)
	}
	out, _, err := execCmd(t, newClientRootCmd(), "", "box", "template", "ls", "--space", "default")
	if err != nil || method != "box.template.list" || !strings.Contains(out, "manager") {
		t.Fatalf("in-box ls route %s: %q, %v", method, out, err)
	}

}

func TestBoxTemplateRetiredProvenanceRemainsReadable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	stubStoppedSpaceResolver(t)
	const old = "builtin/chat-reviewer"
	cfg := &agentbox.Config{
		Name: "reader", Space: "default", Agent: "none", Account: "none", Image: "ubuntu:24.04",
		Template: &agentbox.TemplateProvenance{Reference: old},
		Workdir:  agentbox.NewEphemeralWorkdir("reader"),
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"show", "inspect"} {
		out, _, err := execCmd(t, newRootCmd(), "", "box", command, cfg.Name, "--json")
		if err != nil || !strings.Contains(out, old) {
			t.Fatalf("box %s lost saved provenance %s: %q, %v", command, old, out, err)
		}
	}
}

func TestTemplateVariantModelRequestPreview(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, boxtemplate.TemplateCatalog, "work")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := []byte("agent: codex\nmodel: default-model\neffort: medium\nvariants: [{name: deep, model: chosen-model, effort: high}]\n")
	if err := os.WriteFile(filepath.Join(dir, boxtemplate.ManifestFile), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	template, err := boxtemplate.Load(root, "user/work")
	if err != nil {
		t.Fatal(err)
	}
	variant := template.Variants[0]
	cmd := &cobra.Command{}
	cmd.Flags().String("effort", "", "")
	if err := cmd.Flags().Set("effort", ""); err != nil {
		t.Fatal(err)
	}
	opts := agentboxCreateOptions{template: &resolvedCreateTemplate{variant: variant, origins: map[string]string{}}}
	applyTemplateSettings(cmd, &opts, variant.Settings)
	var out bytes.Buffer
	if err := printTemplatePreview(&out, templatePreview{Model: opts.Model, Effort: opts.Effort, Origins: opts.template.origins}, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`Requested model "chosen-model" (variant deep)`, `Requested effort "" (override)`} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("preview missing %q in %s", want, out.String())
		}
	}
}
