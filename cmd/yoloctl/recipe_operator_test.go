package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/recipe"
	"github.com/spf13/cobra"
)

func stubOperatorRecipeTarget(t *testing.T, call func(context.Context, controller.Request, controller.ClientIO) error) {
	t.Helper()
	stubOperatorClient(t, &controller.OperatorClient{Space: "dev", Generation: "current"})
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	previous := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = previous })
	controllerTargetForCommand = func(ctx context.Context, cmd *cobra.Command) (controllerTarget, error) {
		target, err := selectControllerTarget(ctx, cmd)
		if err == nil {
			if !target.Operator || target.Space != "dev" {
				t.Fatalf("recipe did not use the operator target: %+v", target)
			}
			target.Call = call
		}
		return target, err
	}
}

func TestOperatorRecipeRunUsesCurrentSpace(t *testing.T) {
	f := &fakeRecipeController{runtime: boxstate.RuntimeRunning, exitRec: intp(0), stdout: "# branch.head main\n"}
	stubOperatorRecipeTarget(t, f.call)
	out, _, err := execCmd(t, newClientRootCmd(), "", "recipe", "run", "workdir-changes", "builder")
	if err != nil || !strings.Contains(out, "outcome=ok") {
		t.Fatalf("operator recipe run: %v\n%s", err, out)
	}
	if f.methods() != "box.inventory,box.exec" || f.calls[1].Space != "dev" || f.calls[1].Args[0] != "builder" {
		t.Fatalf("recipe used unexpected operations or scope: %+v", f.calls)
	}
	f.calls = nil
	file := filepath.Join(t.TempDir(), "recipe.yaml")
	if err := os.WriteFile(file, []byte("version: 1\nsteps:\n  - stop: {outcome: ok}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err = execCmd(t, newClientRootCmd(), "", "recipe", "run", "--file", file, "builder")
	if err != nil || !strings.Contains(out, "outcome=ok") || f.methods() != "box.inventory" {
		t.Fatalf("local recipe file: %v, %v\n%s", err, f.calls, out)
	}
	f.calls = nil
	_, _, err = execCmd(t, newClientRootCmd(), "", "recipe", "run", "workdir-changes", "builder", "--space", "elsewhere")
	if err == nil || !strings.Contains(err.Error(), "limited to its current space") || len(f.calls) != 0 {
		t.Fatalf("foreign space reached an operation: %v, %+v", err, f.calls)
	}
}

func TestOperatorRecipeCatalogReadsLocalFiles(t *testing.T) {
	stubOperatorRecipeTarget(t, func(context.Context, controller.Request, controller.ClientIO) error {
		t.Fatal("local recipe inspection called the controller")
		return nil
	})
	// A permissive regression must neither invoke a real editor nor alter a
	// real catalog. All files and possible effects are private to the fixture.
	t.Setenv("EDITOR", "false")
	name := "local-probe"
	path, err := recipe.CustomPath(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const local = "version: 1\nsteps:\n  - stop: {outcome: ok}\n"
	if err := os.WriteFile(path, []byte(local), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"ls"}, name},
		{[]string{"show", name}, "version: 1"},
		{[]string{"check", name, "--json"}, `"valid": true`},
		{[]string{"check", "--file", path, "--json"}, `"valid": true`},
	} {
		out, _, err := execCmd(t, newClientRootCmd(), "", append([]string{"recipe"}, tc.args...)...)
		if err != nil || !strings.Contains(out, tc.want) {
			t.Fatalf("recipe %v: %v\n%s", tc.args, err, out)
		}
	}
	for _, args := range [][]string{{"copy", "quota", "new-copy"}, {"edit", name}, {"destroy", name}} {
		_, _, err := execCmd(t, newClientRootCmd(), "", append([]string{"recipe"}, args...)...)
		if err == nil || !strings.Contains(err.Error(), "this box operator grants") {
			t.Fatalf("catalog mutation escaped the guard: %v: %v", args, err)
		}
	}
	if after, err := os.ReadFile(path); err != nil || string(after) != local {
		t.Fatalf("local recipe changed: %q, %v", after, err)
	}
}

func TestOperatorQuotaUsesRegisteredAttachAdmission(t *testing.T) {
	for _, name := range []string{"authorized", "revoked after inventory"} {
		t.Run(name, func(t *testing.T) {
			hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "dev", Generation: "current"}
			principal := controller.Principal{Box: "operator", Incarnation: strings.Repeat("a", 32)}
			var requests []controller.Request
			var executed []string
			server := controller.Server{
				Hello: hello, Operations: controllerOperations, Receipts: controller.Receipts{Dir: t.TempDir()},
				CheckPrincipal: func(_ context.Context, p controller.Principal) error {
					if p != principal {
						return errors.New("unexpected principal")
					}
					if name == "revoked after inventory" && len(executed) != 0 {
						return errors.New("box operator grant has been revoked")
					}
					return nil
				},
				Execute: func(_ context.Context, _ controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
					executed = append(executed, req.Method)
					if req.Method != "box.inventory" {
						return 2, errors.New("fixture stopped the attach before any input")
					}
					state := exactBox(3, exactHolder, exactHolder)
					state.Name, state.Declaration = "opus", boxstate.DeclarationDeclared
					views := []controllerBoxView{{State: state, Config: &agentbox.Config{
						ID: agentbox.NewIdentity(), Agent: "claude", Account: "agent-account",
					}}}
					return 0, json.NewEncoder(streams.Out).Encode(views)
				},
			}
			stubOperatorRecipeTarget(t, func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				requests = append(requests, req)
				client, worker := net.Pipe()
				done := make(chan struct{})
				go func() {
					defer close(done)
					server.ServeConn(ctx, worker, principal)
				}()
				err := controller.Call(ctx, client, hello, req, streams)
				<-done
				return err
			})
			out, _, err := execCmd(t, newClientRootCmd(), "", "recipe", "run", "quota", "opus")
			if err == nil || !strings.Contains(out, "outcome=unconfirmed") || len(requests) != 2 {
				t.Fatalf("quota did not reach exactly one guarded attach: %v, %v\n%s", err, requests, out)
			}
			attach := requests[1]
			if requests[0].Method != "box.inventory" || attach.Method != "box.attach" || attach.Space != "dev" ||
				!slices.Equal(attach.Args, []string{"opus"}) || !slices.Equal(attach.Flags["box-use"], []string{"true"}) ||
				!slices.Equal(attach.Flags["chat-generation"], []string{"3"}) ||
				!slices.Equal(attach.Flags["chat-holder"], []string{exactHolder}) || attach.Flags["chat-allow-start"] != nil {
				t.Fatalf("quota escaped exact-session box use: %+v", requests)
			}
			want := []string{"box.inventory"}
			if name == "authorized" {
				want = append(want, "box.attach")
			}
			if !slices.Equal(executed, want) {
				t.Fatalf("server executed %v, want %v", executed, want)
			}
		})
	}
}
