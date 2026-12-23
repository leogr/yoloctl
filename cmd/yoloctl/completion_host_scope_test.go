package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/spf13/cobra"
)

// Hunt I, finding 6. `audit logs` and `audit export` take a host space, but
// their completion asks the selected space's controller, which knows only its own.
func TestBughuntI6AuditCompletesHostSpaces(t *testing.T) {
	auditCompletionHost(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("YOLOCTL_SPACE", "stopped")
	for _, name := range []string{"alpha", "beta", "stopped"} {
		saveSpaceForTest(t, name, t.TempDir())
	}
	// Make the host inventory deterministic without consulting a real VM.
	home, err := layout.LimaHome()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "yolo-alpha"), 0700); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := `#!/bin/sh
[ "$*" = 'list --format json' ] || exit 37
printf '%s\n' '{"name":"yolo-alpha","status":"Running"}' '{"name":"yolo-beta","status":"Running"}' '{"name":"yolo-stopped","status":"Stopped"}'
`
	if err := os.WriteFile(filepath.Join(bin, "limactl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	old := selectCompletionTarget
	t.Cleanup(func() { selectCompletionTarget = old })
	selectCompletionTarget = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{}, errors.New("the selected space is stopped")
	}
	want := []string{"alpha", "beta", fmt.Sprintf(":%d", cobra.ShellCompDirectiveNoFileComp)}
	if got := hostCompletion(t, "space", "stop", ""); !slices.Equal(got, want) {
		t.Fatalf("fixture: running space completion %q, want %q", got, want)
	}
	for _, command := range []string{"logs", "export"} {
		got := hostCompletion(t, "audit", command, "")
		if command == "export" {
			// Cobra also offers the required --output flag; it must retain that
			// flag while returning the host positional candidates.
			if !slices.ContainsFunc(got, func(v string) bool { return strings.HasPrefix(v, "--output\t") }) {
				t.Errorf("audit export lost its required flag: %q", got)
			}
			got = slices.DeleteFunc(got, func(v string) bool { return strings.HasPrefix(v, "--output\t") })
		}
		if !slices.Equal(got, want) {
			t.Errorf("audit %s offers %q, want %q", command, got, want)
		}
	}
	// A supplied --space makes another positional redundant. The required
	// export flag is still offered when output is absent (checked above).
	none := fmt.Sprintf(":%d", cobra.ShellCompDirectiveNoFileComp)
	for _, command := range []string{"logs", "export"} {
		args := []string{"audit", command}
		if command == "export" {
			args = append(args, "--output", filepath.Join(t.TempDir(), "events.jsonl"))
		}
		for _, prefix := range []string{"", "b"} {
			query := append(slices.Clone(args), "--space", "alpha", prefix)
			if got := hostCompletion(t, query...); !slices.Equal(got, []string{none}) {
				t.Errorf("%v offers redundant positional %q", query, got)
			}
		}
	}

	// Controller-owned box names follow the same space selection as execution.
	// Use distinct box names so routing to the default instead of beta fails.
	t.Setenv("YOLOCTL_SPACE", "alpha")
	calls := 0
	selectCompletionTarget = func(_ context.Context, cmd *cobra.Command) (controllerTarget, error) {
		space, err := selectedSpace(cmd)
		if err != nil {
			return controllerTarget{}, err
		}
		return controllerTarget{Space: space, Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
			calls++
			var query completionRequest
			if err := json.Unmarshal(req.Payload, &query); err != nil {
				return err
			}
			if query.Flag != "box" || req.Space != space {
				t.Fatalf("unexpected query: %+v, space %q", query, req.Space)
			}
			return json.NewEncoder(streams.Out).Encode(completionResult{Values: []string{space + "-coder"}, Directive: cobra.ShellCompDirectiveNoFileComp})
		}}, nil
	}
	for _, command := range []string{"logs", "export"} {
		args := []string{"audit", command}
		if command == "export" {
			args = append(args, "--output", filepath.Join(t.TempDir(), "events.jsonl"))
		}
		for _, tc := range []struct {
			target []string
			want   string
		}{
			{nil, "alpha-coder"},
			{[]string{"beta"}, "beta-coder"},
			{[]string{"--space", "beta"}, "beta-coder"},
			{[]string{"--space", "beta", "beta"}, "beta-coder"},
		} {
			query := append(slices.Clone(args), tc.target...)
			query = append(query, "--box", "")
			if got := hostCompletion(t, query...); !slices.Equal(got, []string{tc.want, none}) {
				t.Errorf("%v offers %q, want %q", query, got, tc.want)
			}
		}
		for _, target := range [][]string{{"--space", "alpha", "beta"}, {"../bad"}, {"alpha", "beta"}} {
			query := append(slices.Clone(args), target...)
			query = append(query, "--box", "")
			prior := calls
			if got := hostCompletion(t, query...); !slices.Equal(got, []string{none}) || calls != prior {
				t.Errorf("%v: invalid scope offered %q, calls %d -> %d", query, got, prior, calls)
			}
		}
	}
}

// Verify audit space completion is still inaccessible to an operator.
func TestAuditCompletionDoesNotExposeHostSpacesToOperator(t *testing.T) {
	auditCompletionHost(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveSpaceForTest(t, "alpha", t.TempDir())
	stubOperatorClient(t, &controller.OperatorClient{Space: "alpha"})
	for _, command := range []string{"logs", "export"} {
		cmd := findByPath(newClientRootCmd(), "audit", command)
		if cmd == nil {
			t.Fatal("fixture: audit command missing")
		}
		values, directive := cmd.ValidArgsFunction(cmd, nil, "")
		if len(values) != 0 || directive != cobra.ShellCompDirectiveNoFileComp {
			t.Errorf("audit %s: %q, directive %v", command, values, directive)
		}
	}
}

// Hunt I, finding 7. `box list --workdir ~/…` completes nothing: the typed
// text goes to the controller, whose home and folder are the VM's.
func TestBughuntI7WorkdirFilterCompletesHomePaths(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	home, vmHome := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(home)
	workdir := filepath.Join(home, "src", "project")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	saveSpaceForTest(t, "work", workdir)
	saveCompletionBoxAt(t, "work", "one", workdir)
	old := selectCompletionTarget
	t.Cleanup(func() { selectCompletionTarget = old })
	selectCompletionTarget = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "work", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
			if err := os.Setenv("HOME", vmHome); err != nil {
				return err
			}
			defer func() { _ = os.Setenv("HOME", home) }()
			if err := os.Chdir(vmHome); err != nil {
				return err
			}
			defer func() { _ = os.Chdir(home) }()
			return runControllerCompletionInto(ctx, controller.Principal{}, req, streams.Out)
		}}, nil
	}
	for typed, want := range map[string]string{home + "/s": workdir, "~/s": "~/src/project", "src/p": "src/project"} {
		if got := hostCompletion(t, "box", "list", "--space", "work", "--workdir", typed); !slices.Equal(got, []string{want, fmt.Sprintf(":%d", cobra.ShellCompDirectiveNoFileComp)}) {
			t.Errorf("--workdir %s<Tab> offers %q, want %q", typed, got, want)
		}
	}
}

// Cobra trims every candidate it prints. A saved folder with a space at its end
// would arrive as another folder, so both commands that offer one leave it out.
func TestSavedFolderCompletionLeavesOutNamesThatCobraWouldTrim(t *testing.T) {
	stubOperatorClient(t, nil)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	folders := []string{root + "/notes", root + "/notes ", root + "/notes a", root + "/old "}
	var mounts []spaceconfig.Mount
	for _, folder := range folders {
		mounts = append(mounts, spaceconfig.Mount{Source: folder, Writable: true})
	}
	saveSpaceForTest(t, "work", folders[0], mounts...)
	boot := saveSpaceLookupFixture(t, "granted")
	boot.Mounts = mounts
	if err := boot.Save(); err != nil {
		t.Fatal(err)
	}
	for i, folder := range folders {
		saveCompletionBoxAt(t, "work", fmt.Sprintf("box%d", i), folder)
	}
	old := selectCompletionTarget
	t.Cleanup(func() { selectCompletionTarget = old })
	selectCompletionTarget = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "work", Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
			return runControllerCompletionInto(ctx, controller.Principal{}, req, streams.Out)
		}}, nil
	}
	want := []string{folders[0], folders[2], fmt.Sprintf(":%d", cobra.ShellCompDirectiveNoFileComp)}
	for _, typed := range []string{"", root + "/"} {
		for _, command := range [][]string{
			{"box", "list", "--space", "work", "--workdir"},
			{"space", "mount", "remove", "granted"},
		} {
			if got := hostCompletion(t, append(command, typed)...); !slices.Equal(got, want) {
				t.Errorf("%q %q offers %q, want %q", command, typed, got, want)
			}
		}
	}
}

// Cobra emits the flag's value alone for the equals form, including when
// invoked by the real client completion entry point used by the palette.
func TestSpaceEqualsCompletionProtocol(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveSpaceForTest(t, "alpha", t.TempDir())
	got := hostCompletion(t, "box", "list", "--space=al")
	want := []string{"alpha", fmt.Sprintf(":%d", cobra.ShellCompDirectiveNoFileComp)}
	if !slices.Equal(got, want) {
		t.Errorf("equals completion protocol: %q, want %q", got, want)
	}
}

func TestOperatorWorkdirCompletionKeepsItsOwnPrefix(t *testing.T) {
	stubOperatorClient(t, &controller.OperatorClient{Space: "work"})
	old := selectCompletionTarget
	t.Cleanup(func() { selectCompletionTarget = old })
	selectCompletionTarget = func(context.Context, *cobra.Command) (controllerTarget, error) {
		return controllerTarget{Space: "work", Operator: true, Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
			var query completionRequest
			if err := json.Unmarshal(req.Payload, &query); err != nil {
				return err
			}
			if query.Flag != "workdir" || query.Prefix != "~/s" {
				t.Fatalf("operator completion changed the query: %+v", query)
			}
			return json.NewEncoder(streams.Out).Encode(completionResult{Values: []string{"~/src"}, Directive: cobra.ShellCompDirectiveNoFileComp})
		}}, nil
	}
	cmd := findByPath(newClientRootCmd(), "box", "list")
	cmd.SetContext(t.Context())
	complete, ok := cmd.GetFlagCompletionFunc("workdir")
	if !ok {
		t.Fatal("workdir completion is missing")
	}
	got, directive := complete(cmd, nil, "~/s")
	if !slices.Equal(got, []string{"~/src"}) || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Fatalf("operator candidates %q, directive %v", got, directive)
	}
}
