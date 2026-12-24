package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/boxuse"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

const missingDevBox = `box "ghost" does not exist in space "dev"`

func missingBoxFixture(t *testing.T) (setRuntime func([]container.Container, error)) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	saveSpaceForTest(t, "dev", "/work")
	dir, err := layout.BoxesDir("dev")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	old := newBoxStateResolver
	t.Cleanup(func() { newBoxStateResolver = old })
	var rows []container.Container
	var inventoryErr error
	newBoxStateResolver = func() boxstate.Resolver {
		return boxstate.Resolver{
			ListSpaces: func(context.Context) ([]vmhost.Instance, error) {
				return []vmhost.Instance{{Name: "dev", Status: "Running"}}, nil
			},
			ListContainers: func(context.Context, string) ([]container.Container, error) { return rows, inventoryErr },
			ProbeSession:   func(context.Context, string, string, bool) boxstate.SessionInfo { return boxstate.SessionInfo{} },
			InspectActual: func(context.Context, *agentbox.Config) (agentbox.ActualState, error) {
				t.Fatal("missing box reached runtime drift")
				return agentbox.ActualState{}, nil
			},
			ComposePolicy: func(*agentbox.Config) ([]byte, error) {
				t.Fatal("missing box reached policy composition")
				return nil, nil
			},
		}
	}
	return func(r []container.Container, err error) { rows, inventoryErr = r, err }
}

func requireMissingDevBox(t *testing.T, err error) {
	t.Helper()
	var missing *missingBoxError
	if !errors.As(err, &missing) || err.Error() != missingDevBox || classifyError(err) != 1 {
		t.Fatalf("wanted exact user error, got %v (exit %d)", err, classifyError(err))
	}
}

func TestMissingBoxCommandWording(t *testing.T) {
	missingBoxFixture(t)
	for _, tc := range []struct {
		name string
		make func() *cobra.Command
		args []string
	}{
		{"show", newAgentboxShowCmd, nil},
		{"show JSON", newAgentboxShowCmd, []string{"--json"}},
		{"inspect", newAgentboxInspectCmd, nil},
		{"inspect JSON", newAgentboxInspectCmd, []string{"--json"}},
		{"session", newAgentboxSessionCmd, nil},
		{"destroy", newAgentboxDestroyCmd, []string{"--force"}},
		{"start", newAgentboxStartCmd, []string{"--no-attach"}},
		{"restart", newAgentboxRestartCmd, []string{"--no-attach"}},
		{"recreate", newAgentboxRecreateCmd, []string{"--force", "--no-attach"}},
		{"set", newAgentboxSetCmd, []string{"--cpus", "2"}},
		{"diff", newAgentboxDiffCmd, nil},
		{"reconcile", newAgentboxReconcileCmd, []string{"--dry-run"}},
		{"rebuild", newAgentboxReconcileCmd, []string{"--rebuild"}},
		{"edit", newAgentboxEditCmd, nil},
		{"copy", newAgentboxCopyCmd, []string{"twin", "--manifest-only"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := tc.make()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(io.Discard)
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			cmd.SetArgs(append([]string{"ghost", "--space", "dev"}, tc.args...))
			requireMissingDevBox(t, cmd.ExecuteContext(t.Context()))
			if out.Len() != 0 {
				t.Fatalf("unexpected stdout: %q", &out)
			}
		})
	}
	requireMissingDevBox(t, preflightBoxExec(t.Context(), "dev", "ghost"))
}

// Both the shortcut and the locked join see a missing unit. An
// indeterminate probe must still fail before any launch or mutation.
func stubMissingBoxHolder(t *testing.T) {
	t.Helper()
	oldActive, oldState := holderUnitActiveFn, holderUnitStateFn
	t.Cleanup(func() { holderUnitActiveFn, holderUnitStateFn = oldActive, oldState })
	holderUnitActiveFn = func(context.Context, *container.Client, string) bool { return false }
	holderUnitStateFn = func(context.Context, *container.Client, string) (bool, error) { return false, nil }
}

func TestMissingBoxWorkerRoutesAndOrphanControl(t *testing.T) {
	setRuntime := missingBoxFixture(t)
	stubMissingBoxHolder(t)
	ctx := t.Context()
	attach := func() error {
		_, err := ensureAgentSession(ctx, container.New("dev"), "dev", "ghost", io.Discard, false, new(bool), sessionStartOptions{})
		return err
	}
	requireMissingDevBox(t, attach())
	cache := func() error {
		_, err := clearStoppedBoxCache(ctx, "dev", "ghost",
			func(ctx context.Context, s, n string) (boxstate.Box, error) {
				return newBoxStateResolver().ResolveOne(ctx, s, n, boxstate.RuntimeInventory)
			}, func(context.Context, string) (uint64, error) {
				t.Fatal("cache clear reached a write")
				return 0, nil
			})
		return err
	}
	requireMissingDevBox(t, cache())
	copySource := controller.Request{Method: "box.copy-source", Space: "dev", Args: []string{"ghost"}}
	if handled, err := runControllerDocument(ctx, copySource, ""); !handled {
		t.Fatal("copy source not handled")
	} else {
		requireMissingDevBox(t, err)
	}
	path, err := layout.BoxPath("dev", "ghost")
	if err != nil {
		t.Fatal(err)
	}
	oldDoc := controllerDocumentFn
	controllerDocumentFn = func(string, string, string) (editDocument, error) {
		return controllerDocumentAt(filepath.Dir(filepath.Dir(path)), "generation", "box", "ghost", "catalog")
	}
	t.Cleanup(func() { controllerDocumentFn = oldDoc })
	for _, method := range []string{"box.edit.get", "box.edit.apply"} {
		req := controller.Request{Method: method, Space: "dev", Args: []string{"ghost"}}
		if handled, err := runControllerDocument(ctx, req, ""); !handled {
			t.Fatal("edit not handled")
		} else {
			requireMissingDevBox(t, err)
		}
	}
	data, err := json.Marshal(boxFilesRequest{Box: "ghost", Source: "/tmp/report"})
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	requireMissingDevBox(t, runControllerBoxFiles(ctx, controller.Request{Method: "box.files.export", Space: "dev", Payload: data}, &archive, io.Discard))
	if archive.Len() != 0 {
		t.Fatal("missing target produced a tar stream")
	}

	setRuntime([]container.Container{{ID: firstID, Name: "ghost", Status: "Up"}}, nil)
	// box create would refuse beside the container, so destroy comes first.
	const orphan = `box "ghost" has no settings in space "dev", but its container still exists. Files stored only in it are lost when you remove it: yoloctl box destroy ghost --space dev. Then create the box again: yoloctl box create ghost --space dev --agent AGENT`
	if err := attach(); err == nil || err.Error() != orphan {
		t.Fatalf("orphan attach: got %v, want %q", err, orphan)
	}
	if err := cache(); err == nil || !strings.Contains(err.Error(), "cache retained") {
		t.Fatalf("orphan cache: %v", err)
	}
	_, err = loadBoxCommandManifest(ctx, "dev", "ghost")
	if err == nil || !strings.Contains(err.Error(), "not managed by yoloctl") {
		t.Fatalf("orphan start/read: %v", err)
	}
	setRuntime(nil, errors.New("inventory unavailable"))
	if err := attach(); err == nil || strings.Contains(err.Error(), "container still exists") {
		t.Fatalf("attach without an inventory: %v", err)
	}
	_, err = loadBoxCommandManifest(ctx, "dev", "ghost")
	if err == nil || !strings.Contains(err.Error(), "not managed by yoloctl") {
		t.Fatalf("unavailable inventory: %v", err)
	}
}

type missingLogFixture struct {
	rows       []container.Container
	listErr    error
	logErr     error
	selector   string
	follow     bool
	listCalled int
}

func (f *missingLogFixture) ListQuiet(_ context.Context, label string) ([]container.Container, error) {
	if label != "" {
		return nil, errors.New("logs inventory was filtered")
	}
	f.listCalled++
	return f.rows, f.listErr
}

func (f *missingLogFixture) Logs(_ context.Context, selector string, follow bool) error {
	f.selector, f.follow = selector, follow
	return f.logErr
}

func TestMissingBoxLogsPreservesEngineSelectors(t *testing.T) {
	missingBoxFixture(t)
	const prefix = "abcdef0123456"
	row := container.Container{ID: prefix + strings.Repeat("7", 64-len(prefix)), Name: "retained"}
	second := container.Container{ID: prefix + strings.Repeat("8", 64-len(prefix)), Name: "another"}
	ambiguous := errors.New("engine ambiguity")
	for _, tc := range []struct {
		name     string
		selector string
		follow   bool
		fixture  missingLogFixture
	}{
		{"name", "retained", false, missingLogFixture{rows: []container.Container{row}}},
		{"long prefix", prefix, false, missingLogFixture{rows: []container.Container{row}}},
		{"follow long prefix", prefix, true, missingLogFixture{rows: []container.Container{row}}},
		{"ambiguous", prefix, true, missingLogFixture{rows: []container.Container{row, second}, logErr: ambiguous}},
		{"short ID possible match", prefix, true, missingLogFixture{rows: []container.Container{{ID: prefix[:12], Name: "other"}}}},
		{"incomplete inventory ID", "ghost", true, missingLogFixture{rows: []container.Container{{ID: "abcdef", Name: "other"}}}},
		{"failed inventory", "ghost", false, missingLogFixture{listErr: errors.New("list failed")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := runBoxLogs(t.Context(), "dev", tc.selector, tc.follow, &tc.fixture)
			if err != tc.fixture.logErr || tc.fixture.listCalled != 1 || tc.fixture.selector != tc.selector || tc.fixture.follow != tc.follow {
				t.Fatalf("engine path: %v, %+v", err, tc.fixture)
			}
		})
	}
	f := &missingLogFixture{rows: []container.Container{{ID: prefix[:12], Name: "other"}}}
	requireMissingDevBox(t, runBoxLogs(t.Context(), "dev", "ghost", true, f))
	if f.selector != "" {
		t.Fatal("opened a log stream for a missing box")
	}
}

func TestMissingBoxStopKeepsSuccessAndBothReads(t *testing.T) {
	for _, busy := range []bool{false, true} {
		for _, proof := range []bool{false, true} {
			for _, declarationAbsent := range []bool{false, true} {
				var out strings.Builder
				release := bindCLITestLogger(t, &out)
				reads, leaves, cleanup := 0, 0, 0
				read := func(context.Context) (boxTarget, error) { reads++; return boxTarget{Absent: proof}, nil }
				leaf := func() bool { leaves++; return declarationAbsent }
				step := func(context.Context) error { cleanup++; return nil }
				stop := func(context.Context, string) error { t.Fatal("engine stop on an absent target"); return nil }
				var err error
				if busy {
					err = stopTargetBeside(t.Context(), "ghost", besideSteps{space: "dev", read: read, stop: stop, leafAbsent: leaf})
				} else {
					err = runBoxStop(t.Context(), "ghost", boxStopSteps{
						space: "dev", read: read, leafAbsent: leaf,
						holder:       func(ctx context.Context, _ bool) error { return step(ctx) },
						forwards:     func(ctx context.Context, _ bool) error { return step(ctx) },
						stop:         func(ctx context.Context, target boxTarget) error { return stop(ctx, target.ID) },
						sessionState: step, reapNamespaces: step,
					})
				}
				release()
				if err != nil || reads != 2 || leaves > 1 || !busy && cleanup != 4 {
					t.Fatalf("stop result: err=%v reads=%d leaf=%d cleanup=%d", err, reads, leaves, cleanup)
				}
				if got := strings.Contains(out.String(), missingDevBox); got != (proof && declarationAbsent) {
					t.Fatalf("busy=%v proof=%v absent=%v: %s", busy, proof, declarationAbsent, out.String())
				}
			}
		}
	}
}

func TestMissingBoxStopRequiresNamedInspectAbsence(t *testing.T) {
	for _, row := range []struct {
		name, reply string
		exit        string
		absent      bool
	}{
		{"absent", `time="2026-11-27T00:00:00Z" level=fatal msg="1 errors: [no such object ghost]"`, "1", true},
		{"engine unavailable", "sudo: nerdctl: command not found", "1", false},
		{"different name", "1 errors: [no such object ghost-other]", "1", false},
	} {
		t.Run(row.name, func(t *testing.T) {
			client, _ := maintenanceTargetFixture(t, "")
			missingBoxFixture(t)
			dir := os.Getenv("YOLOCTL_TEST_MAINTENANCE_DIR")
			calls := filepath.Join(dir, "stop-inspects")
			t.Setenv("YOLOCTL_MISSING_STOP_CALLS", calls)
			t.Setenv("YOLOCTL_MISSING_STOP_REPLY", row.reply)
			t.Setenv("YOLOCTL_MISSING_STOP_EXIT", row.exit)
			sh := `#!/bin/sh
case "$*" in
    *"inspect --type container ghost")
        printf 'inspect\n' >> "$YOLOCTL_MISSING_STOP_CALLS"
        case "$YOLOCTL_MISSING_STOP_EXIT" in
            0) printf '%s\n' "$YOLOCTL_MISSING_STOP_REPLY" ;;
            *) printf '%s\n' "$YOLOCTL_MISSING_STOP_REPLY" >&2 ;;
        esac
        exit "$YOLOCTL_MISSING_STOP_EXIT"
        ;;
    *"inspect ghost") echo '[{"Id":"sha256:image","RepoTags":["ghost:latest"]}]' ;; # an image hides it
    *) exit 8 ;;
esac
`
			if err := os.WriteFile(filepath.Join(dir, "limactl"), []byte(sh), 0700); err != nil {
				t.Fatal(err)
			}
			for _, busy := range []bool{false, true} {
				var output strings.Builder
				restore := bindCLITestLogger(t, &output)
				var err error
				if busy {
					err = stopTargetBeside(t.Context(), "ghost", liveBesideSteps(client, "dev", "ghost"))
				} else {
					live := liveBoxStopSteps(client, "dev", "ghost", io.Discard)
					step := func(context.Context) error { return nil }
					live.holder, live.forwards = func(context.Context, bool) error { return nil }, func(context.Context, bool) error { return nil }
					live.sessionState, live.reapNamespaces = step, step
					err = runBoxStop(t.Context(), "ghost", live)
				}
				restore()
				if err != nil || strings.Contains(output.String(), missingDevBox) != row.absent {
					t.Fatalf("busy=%v, result=%v, output=%q", busy, err, output.String())
				}
			}
			log, err := os.ReadFile(calls)
			if err != nil || string(log) != strings.Repeat("inspect\n", 4) {
				t.Fatalf("expected two reads per stop: %q, %v", log, err)
			}
		})
	}
}

func TestMissingBoxTransportKeepsIndependentErrors(t *testing.T) {
	exit := &controller.ExitError{Status: 1, Remedy: controller.MissingBoxRemedy, Message: missingDevBox, Rendered: true}
	joined := errors.Join(boxuse.ErrReadyEOF, exit)
	if got := settleMissingBoxStream(joined, exit, boxuse.ErrReadyEOF); got != exit {
		t.Fatalf("empty handshake: %v", got)
	}
	if got := settleMissingBoxStream(errors.Join(joined, io.ErrShortWrite), exit, boxuse.ErrReadyEOF); !errors.Is(got, io.ErrShortWrite) || controller.OutcomeRendered(got) {
		t.Fatalf("output failure hidden: %v", got)
	}
	if got := settleMissingBoxStream(errors.Join(exit, context.Canceled), exit, nil); !errors.Is(got, context.Canceled) || controller.OutcomeRendered(got) {
		t.Fatalf("cancellation hidden: %v", got)
	}
}

func TestMissingBoxWorkerExitRoundTrip(t *testing.T) {
	missingBoxFixture(t)
	stubMissingBoxHolder(t)
	hello := controller.Hello{Protocol: controller.ProtocolVersion, Bundle: "fixture", Space: "dev", Generation: "generation"}
	for _, action := range []string{"attach", "batch", "copy-file", "copy-raw"} {
		t.Run(action, func(t *testing.T) {
			server := controller.Server{Hello: hello, Operations: controllerOperations, Receipts: controller.Receipts{Dir: t.TempDir()}}
			server.Execute = func(ctx context.Context, _ controller.Principal, req controller.Request, streams controller.Streams) (int, error) {
				var err error
				if req.Method == "box.files.export" {
					err = runControllerBoxFiles(ctx, req, streams.Out, streams.Err)
				} else {
					err = ensureAndAttachSession(ctx, container.New("dev"), req.Space, req.Args[0], streams.Err, false, false, sessionStartOptions{})
				}
				var wire bytes.Buffer
				log := prettylog.New(&wire, prettylog.Options{Format: prettylog.FormatWire, Verbosity: prettylog.Normal})
				err = finishMissingBoxWorker(log, err)
				if closeErr := log.Close(); closeErr != nil {
					return 2, closeErr
				}
				for _, record := range readCLIRecords(t, &wire) {
					if logErr := streams.Log.Handle(ctx, record); logErr != nil {
						return 2, logErr
					}
				}
				return controllerInternalStatus(streams.Err, err), nil
			}
			call := func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				local, remote := net.Pipe()
				done := make(chan struct{})
				go func() { defer close(done); server.ServeConn(ctx, remote, controller.Principal{}) }()
				err := controller.Call(ctx, local, hello, req, streams)
				<-done
				return err
			}
			var out, stderr bytes.Buffer
			var err error
			if strings.HasPrefix(action, "copy-") {
				oldAllowed, oldStream := boxCPAllowed, boxCPStream
				t.Cleanup(func() { boxCPAllowed, boxCPStream = oldAllowed, oldStream })
				boxCPAllowed = func() error { return nil }
				boxCPStream = func(ctx context.Context, space string, r boxFilesRequest, out, stderr io.Writer) error {
					payload, err := json.Marshal(r)
					if err != nil {
						return err
					}
					return call(ctx, controller.Request{Method: "box.files.export", ID: "missing-box-" + action, Space: space, Payload: payload}, controller.ClientIO{Out: out, Err: stderr})
				}
				dir := t.TempDir()
				target := filepath.Join(dir, "report")
				if action == "copy-raw" {
					target = "-"
				}
				cmd := newAgentboxCPCmd()
				cmd.SetOut(&out)
				cmd.SetErr(&stderr)
				cmd.SilenceErrors = true
				cmd.SetArgs([]string{"ghost:/tmp/report", target, "--space", "dev"})
				err = cmd.ExecuteContext(t.Context())
				entries, listErr := os.ReadDir(dir)
				if listErr != nil || len(entries) != 0 {
					t.Fatalf("copy left files: %v, %v", entries, listErr)
				}
			} else {
				attach := func(ctx context.Context, input io.Reader, output io.Writer) error {
					cmd := &cobra.Command{}
					cmd.SetContext(ctx)
					cmd.SetIn(input)
					cmd.SetOut(output)
					cmd.SetErr(&stderr)
					return callControllerBoxUse(cmd, controllerTarget{Operator: true, Call: call}, controller.Request{
						Method: "box.attach", Args: []string{"ghost"}, ID: "missing-box-" + action, Space: "dev",
					})
				}
				if action == "batch" {
					batch, parseErr := boxuse.ReadBatch(strings.NewReader("{\"id\":\"one\",\"op\":\"screen\"}\n"))
					if parseErr != nil {
						t.Fatal(parseErr)
					}
					err = runBoxUseBatch(t.Context(), &out, batch, attach)
				} else {
					err = attach(t.Context(), strings.NewReader(""), &out)
				}
			}
			if err == nil || err.Error() != missingDevBox || classifyError(err) != 1 ||
				!controller.OutcomeRendered(err) || out.Len() != 0 || strings.Count(stderr.String(), missingDevBox) != 1 {
				t.Fatalf("exit=%d, err=%v, stdout=%q, stderr=%q", classifyError(err), err, out.String(), stderr.String())
			}
		})
	}
}

func TestMissingBoxLeafRequiresAnExistingStore(t *testing.T) {
	missingBoxFixture(t)
	original, err := layout.BoxPath("dev", "ghost")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(original, []byte("invalid: ["), 0600); err != nil {
		t.Fatal(err)
	}
	newBoxStateResolver = func() boxstate.Resolver {
		t.Fatal("an invalid declaration or missing store reached inventory")
		return boxstate.Resolver{}
	}
	if _, err := loadBoxCommandManifest(t.Context(), "dev", "ghost"); err == nil || strings.Contains(err.Error(), missingDevBox) {
		t.Fatalf("invalid YAML: %v", err)
	}
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(original)); err != nil {
		t.Fatal(err)
	}
	if _, err := loadBoxCommandManifest(t.Context(), "dev", "ghost"); err == nil || strings.Contains(err.Error(), missingDevBox) {
		t.Fatalf("absent declaration store: %v", err)
	}
}
