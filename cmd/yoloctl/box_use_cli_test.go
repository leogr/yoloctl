package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/terminal"
	"github.com/spf13/cobra"
)

func TestBoxUseCLIRejectsInvalidLocalActions(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		input string
	}{
		{[]string{"coder", "text"}, ""},
		{[]string{"coder", "text", "value", "--stdin"}, "other"},
		{[]string{"coder", "text", "--stdin"}, strings.Repeat("x", (16<<10)+1)},
		{[]string{"coder", "text", "--stdin"}, "\xff"},
		{[]string{"coder", "text", "\x1b[31m"}, ""},
		{[]string{"coder", "text", "\xff"}, ""},
		{[]string{"coder", "key", "nonsense"}, ""},
		{[]string{"coder", "screen", "--modifier", "ctrl"}, ""},
		{[]string{"coder", "history", "--limit", "201"}, ""},
		{[]string{"coder", "wait", "--wait-timeout", "61s"}, ""},
		{[]string{"coder", "wait", "--settle", "1ns"}, ""},
		{[]string{"coder", "batch"}, ""},
		{[]string{"coder", "batch", "--stdin"}, "{\"id\":\"1\",\"op\":\"screen\"}\nnot JSON"},
	} {
		cmd := newAgentboxUseCmd()
		if err := cmd.ParseFlags(tc.args); err != nil {
			t.Fatal(err)
		}
		if _, err := prepareBoxUseBatch(cmd, cmd.Flags().Args(), strings.NewReader(tc.input)); err == nil {
			t.Fatalf("accepted %q", tc.args)
		}
	}
}

func TestBoxUseCLICompletionAndAttachDelegation(t *testing.T) {
	stubOperatorClient(t, nil)
	root := newClientRootCmd()
	cmd := findByPath(root, "box", "use")
	if cmd == nil {
		t.Fatal("command not registered")
	}
	cmd.SetContext(t.Context())
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"coder"}, "batch"}, {[]string{"coder", "key"}, "arrow_up"},
	} {
		got, flags := cmd.ValidArgsFunction(cmd, tc.args, "")
		if !slices.Contains(got, tc.want) || flags != cobra.ShellCompDirectiveNoFileComp {
			t.Fatalf("completion: %v %v", got, flags)
		}
	}
	fn, ok := cmd.GetFlagCompletionFunc("modifier")
	if !ok {
		t.Fatal("modifier completion missing")
	}
	mods, _ := fn(cmd, nil, "")
	if !slices.Equal(mods, []string{"shift", "ctrl", "alt", "super"}) {
		t.Fatal(mods)
	}
	if err := cmd.Flags().Set("space", "explicit"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Flags().Set(sessionFlag, "new"); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareBoxUseBatch(cmd, []string{"coder", "screen"}, nil); err != nil {
		t.Fatal(err)
	}
	attachRoot, argv := boxUseAttachCommand(cmd)
	attach := findByPath(attachRoot, "box", "attach")
	if err := attach.ParseFlags(argv[2:]); err != nil {
		t.Fatal(err)
	}
	if launchOptions(attach).Override != "new" {
		t.Fatal("lost override on box use")
	}
	if commandMethod(attach) != "box.attach" || attachRoot.Annotations["controller-client"] != "true" {
		t.Fatal("did not select ordinary controller attach")
	}
	if space, _ := attach.Flags().GetString("space"); space != "explicit" {
		t.Fatal("lost space selection")
	}
	for _, flag := range []string{"box-use", "no-autoupdate"} {
		if value, _ := attach.Flags().GetBool(flag); !value {
			t.Fatalf("lost %s", flag)
		}
	}
	if _, registered := controllerOperations["box.use"]; registered {
		t.Fatal("convenience acquired its own RPC authority")
	}
}

// The finite driver runs through the actual frontend/private protocol and
// controller receipt path. Ordinary stdout cannot impersonate session state.
func TestBoxUseCLIBatchUsesExistingManagedFrontend(t *testing.T) {
	schemas := buildBoxUseSchemaChecker(t)
	requestSchema := schemas.schema("request", false)
	responseSchema := schemas.schema("response", true)
	vt, err := terminal.New(3, 40, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = vt.Close() }()
	_, _ = vt.Write([]byte("REAL_SCREEN\r\n> "))
	snapshot, err := vt.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	const wait = `{"id":"watch","op":"wait","timeout_ms":0}`
	const text = `{"id":"1","op":"text","text":"hello"}`
	const key = `{"id":"2","op":"key","key":"enter"}`
	const screen = `{"id":"3","op":"screen"}`
	const reject = `{"id":"reject","op":"wait","since":18446744073709551615,"timeout_ms":0}`
	for _, tc := range []struct {
		name      string
		requests  []string
		types     []string
		ids       []string
		delivered string
		receipt   error
		wantError string
	}{
		{
			name: "success", requests: []string{wait, text, key, screen},
			types: []string{"ready", "screen", "wait", "sent", "sent", "screen", "detached"},
			ids:   []string{"", "yoloctl-baseline-0", "watch", "1", "2", "3", ""}, delivered: "hello\r",
		},
		{
			name: "receipt failed after detach", requests: []string{text},
			types: []string{"ready", "sent", "detached"}, ids: []string{"", "1", ""}, delivered: "hello",
			receipt:   &controller.OutcomeUnknown{ID: "test-batch-receipt", Cause: io.ErrUnexpectedEOF},
			wantError: "per-action results remain valid",
		},
		{
			name: "rejected action stops dispatch", requests: []string{reject, text},
			types: []string{"ready", "error", "detached"}, ids: []string{"", "reject", ""},
			wantError: "remaining actions were not sent",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, line := range tc.requests {
				boxUseRecord(t, requestSchema, line)
			}
			var out, diagnostics bytes.Buffer
			input := make(chan string, 1)
			calls := 0
			target := controllerTarget{Operator: true, Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
				calls++
				if req.Method != "box.attach" || !req.View || req.Terminal || streams.Resize != nil {
					return errors.New("wrong attachment route")
				}
				_, _ = io.WriteString(streams.Out, "UNTRUSTED_STDOUT\n")
				if err := boxUseBootstrap(streams.View, snapshot); err != nil {
					return err
				}
				events, received := make(chan func(*boxUseEmitter) error, 4), make(chan string, 8)
				go boxUseAdmit(streams.In, events, received)
				emitter, data := &boxUseEmitter{view: streams.View}, ""
				for {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case p := <-received:
						data += p
					case event := <-events:
						if err := event(emitter); err != nil {
							return err
						}
					case <-streams.Signals:
						// Each chunk is received before its acceptance releases sent.
						for len(received) > 0 {
							data += <-received
						}
						input <- data
						return tc.receipt
					}
				}
			}}
			stubBoxUseContractTarget(t, target)
			root := newClientRootCmd()
			root.SilenceErrors, root.SilenceUsage = true, true
			root.SetArgs([]string{"box", "use", "coder", "batch", "--stdin", "--timeout", "10s"})
			root.SetIn(strings.NewReader(strings.Join(tc.requests, "\n")))
			root.SetOut(&out)
			root.SetErr(&diagnostics)
			err := root.ExecuteContext(t.Context())
			if tc.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if classifyError(err) == 0 || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("exit=%d err=%v, want %q", classifyError(err), err, tc.wantError)
			}
			if calls != 1 {
				t.Fatalf("attach calls=%d, want 1", calls)
			}
			select {
			case got := <-input:
				if got != tc.delivered {
					t.Fatalf("input=%q, want %q", got, tc.delivered)
				}
			default:
				t.Fatal("holder never observed detach")
			}
			if !strings.Contains(diagnostics.String(), "UNTRUSTED_STDOUT") {
				t.Fatal("lost diagnostic output")
			}
			records := boxUseRecords(t, responseSchema, out.String())
			if len(records) != len(tc.types) {
				t.Fatalf("wrong record count: %s", out.String())
			}
			for i, record := range records {
				id, _ := record["id"].(string)
				if record["type"] != tc.types[i] || id != tc.ids[i] {
					t.Fatalf("record %d: %v, want %s id=%q", i, record, tc.types[i], tc.ids[i])
				}
			}
			if tc.name == "success" {
				if records[2]["timed_out"] != true || !strings.Contains(out.String(), "REAL_SCREEN") ||
					strings.Contains(out.String(), "UNTRUSTED_STDOUT") {
					t.Fatalf("lost wait or screen provenance: %s", out.String())
				}
			}
		})
	}
}

// Bash may implement a heredoc as a pipe or a regular file. Regular files
// cannot join epoll, so both box-use stdin paths read them directly; pipes and
// terminals keep cancellable reads.
func TestBoxUseStdinAcceptsRegularFilesAndPipes(t *testing.T) {
	inputs := map[string]func(*testing.T, string) *os.File{
		"regular": func(t *testing.T, content string) *os.File {
			path := filepath.Join(t.TempDir(), "heredoc")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = f.Close() })
			return f
		},
		"pipe": func(t *testing.T, content string) *os.File {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = r.Close() })
			go func() { _, _ = io.WriteString(w, content); _ = w.Close() }()
			return r
		},
	}
	vt, err := terminal.New(3, 40, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = vt.Close() }()
	_, _ = vt.Write([]byte("STDIN_SCREEN"))
	snapshot, err := vt.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for name, open := range inputs {
		t.Run(name, func(t *testing.T) {
			// Finite: all input is validated before any attachment.
			for _, tc := range []struct {
				args         []string
				input, error string
			}{
				{[]string{"coder", "batch", "--stdin"}, "{\"id\":\"1\",\"op\":\"screen\"}\nnot JSON\n", "batch line 2"},
				{[]string{"coder", "batch", "--stdin"}, strings.Repeat("\n", (256<<10)+1), "exceeds 256 KiB"},
				{[]string{"coder", "text", "--stdin"}, strings.Repeat("x", (16<<10)+1), "exceeds 16 KiB"},
			} {
				cmd := newAgentboxUseCmd()
				cmd.SetIn(open(t, tc.input))
				cmd.SetArgs(tc.args)
				cmd.SetOut(io.Discard)
				cmd.SetErr(io.Discard)
				if err := cmd.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), tc.error) {
					t.Fatalf("%v: %v", tc.args, err)
				}
			}
			cmd := newAgentboxUseCmd()
			if err := cmd.Flags().Set("stdin", "true"); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{"coder", "batch"}, {"coder", "text"}} {
				reader, err := boxUseInput(open(t, "{\"id\":\"1\",\"op\":\"screen\"}\n"))
				if err != nil {
					t.Fatal(err)
				}
				_, err = prepareBoxUseBatch(cmd, args, reader)
				_ = reader.Close()
				if err != nil {
					t.Fatalf("%v: %v", args, err)
				}
			}
			// Persistent: EOF after the requests is an ordinary detach.
			attach := newAgentboxAttachCmd()
			attach.SetContext(t.Context())
			attach.SetIn(open(t, "{\"id\":\"1\",\"op\":\"screen\"}\nnot JSON\n"))
			var out bytes.Buffer
			attach.SetOut(&out)
			attach.SetErr(io.Discard)
			target := controllerTarget{Operator: true, Call: func(ctx context.Context, _ controller.Request, streams controller.ClientIO) error {
				if err := boxUseBootstrap(streams.View, snapshot); err != nil {
					return err
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-streams.Signals:
					return nil
				}
			}}
			if err := callControllerBoxUse(attach, target, controller.Request{ID: "stdin-" + name, Method: "box.attach"}); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{`"type":"screen"`, "STDIN_SCREEN", `"type":"error"`, `"type":"detached"`} {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("missing %s:\n%s", want, out.String())
				}
			}
		})
	}
	file := inputs["regular"](t, "kept")
	reader, err := boxUseInput(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Stat(); err != nil {
		t.Fatal("closing box-use input closed the caller's file:", err)
	}
	// A blocked pipe read still ends with the finite command's context.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := newAgentboxUseCmd()
	cmd.SetIn(r)
	cmd.SetArgs([]string{"coder", "batch", "--stdin"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	done := make(chan error, 1)
	go func() { done <- cmd.ExecuteContext(ctx) }()
	time.AfterFunc(50*time.Millisecond, cancel)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled pipe: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("blocked pipe read was not canceled")
	}
}

// The null device cannot join epoll either. Only the opened descriptor's
// identity qualifies it, so a differently named link reads EOF too, while
// other character devices keep the cancellable reader.
func TestBoxUseStdinReadsNullDeviceAsEOF(t *testing.T) {
	link := filepath.Join(t.TempDir(), "input")
	if err := os.Symlink(os.DevNull, link); err != nil {
		t.Fatal(err)
	}
	vt, err := terminal.New(3, 40, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = vt.Close() }()
	snapshot, err := vt.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"devnull": os.DevNull, "link": link} {
		open := func(t *testing.T) *os.File {
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = f.Close() })
			return f
		}
		t.Run(name, func(t *testing.T) {
			file := open(t)
			reader, err := boxUseInput(file)
			if err != nil {
				t.Fatal(err)
			}
			if data, err := io.ReadAll(reader); err != nil || len(data) != 0 {
				t.Fatalf("null input: %q, %v", data, err)
			}
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := file.Stat(); err != nil {
				t.Fatal("closing box-use input closed the caller's file:", err)
			}
			// Finite: empty input keeps its local error before any attachment.
			for _, tc := range []struct {
				args  []string
				error string
			}{
				{[]string{"coder", "batch", "--stdin"}, "box-use batch is empty"},
				{[]string{"coder", "text", "--stdin"}, "text must contain 1..16384 UTF-8 bytes"},
			} {
				cmd := newAgentboxUseCmd()
				cmd.SetIn(open(t))
				cmd.SetArgs(tc.args)
				cmd.SetOut(io.Discard)
				cmd.SetErr(io.Discard)
				if err := cmd.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), tc.error) {
					t.Fatalf("%v: %v", tc.args, err)
				}
			}
			// Persistent: ready, then an ordinary detach without application input.
			attach := newAgentboxAttachCmd()
			attach.SetContext(t.Context())
			attach.SetIn(open(t))
			var out bytes.Buffer
			attach.SetOut(&out)
			attach.SetErr(io.Discard)
			var sent bytes.Buffer
			target := controllerTarget{Operator: true, Call: func(ctx context.Context, _ controller.Request, streams controller.ClientIO) error {
				drained := make(chan struct{})
				go func() { _, _ = io.Copy(&sent, streams.In); close(drained) }()
				if err := boxUseBootstrap(streams.View, snapshot); err != nil {
					return err
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-streams.Signals:
				}
				<-drained
				return nil
			}}
			if err := callControllerBoxUse(attach, target, controller.Request{ID: "null-" + name, Method: "box.attach"}); err != nil {
				t.Fatal(err)
			}
			ready, detached := strings.Index(out.String(), `"type":"ready"`), strings.Index(out.String(), `"type":"detached"`)
			if ready < 0 || detached < ready || strings.Contains(out.String(), `"type":"error"`) {
				t.Fatalf("frontend output:\n%s", out.String())
			}
			if sent.Len() != 0 {
				t.Fatalf("application input: %q", sent.String())
			}
		})
	}
	zero, err := os.Stat("/dev/zero")
	if err != nil {
		t.Skip(err)
	}
	if isNullDevice(zero) {
		t.Fatal("another character device was treated as the null device")
	}
}

func TestBoxUseCLIKeepsControllerDialError(t *testing.T) {
	oldTarget := controllerTargetForCommand
	t.Cleanup(func() { controllerTargetForCommand = oldTarget })
	dialErr := &net.OpError{Op: "dial", Net: "unix", Err: errors.New("controller fixture refused the connection")}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "finite", args: []string{"box", "use", "coder", "screen"}},
		{name: "persistent", args: []string{"box", "attach", "--box-use", "coder"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			controllerTargetForCommand = func(context.Context, *cobra.Command) (controllerTarget, error) {
				return controllerTarget{Space: "dev", Operator: true, Call: func(_ context.Context, req controller.Request, streams controller.ClientIO) error {
					calls++
					if req.Method != "box.attach" || !req.View || streams.View == nil {
						return errors.New("fixture expected a structured attach")
					}
					return dialErr
				}}, nil
			}
			var out bytes.Buffer
			root := newClientRootCmd()
			root.SetArgs(tc.args)
			root.SetIn(strings.NewReader(""))
			root.SetOut(&out)
			root.SetErr(io.Discard)
			root.SilenceErrors = true
			err := root.ExecuteContext(t.Context())
			if !errors.Is(err, dialErr) || !strings.Contains(err.Error(), dialErr.Error()) ||
				strings.Contains(err.Error(), "session handshake: EOF") || classifyError(err) != exitRuntime ||
				out.Len() != 0 || calls != 1 {
				t.Fatalf("err=%v status=%d stdout=%q calls=%d", err, classifyError(err), out.String(), calls)
			}
		})
	}
}
