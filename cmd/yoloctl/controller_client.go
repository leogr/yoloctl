package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/leogr/yoloctl/internal/config"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/tui"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/leogr/yoloctl/pkg/prettylog/stepview"
	"github.com/muesli/cancelreader"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"
)

type controllerTarget struct {
	Space    string
	DiskID   string
	Mounts   []spaceconfig.Mount // the space's saved grants, on the host only
	Operator bool
	Call     func(context.Context, controller.Request, controller.ClientIO) error
}

// Keep frontend mode detection replaceable in tests: an operator-enabled
// development box has real endpoint metadata outside the fixture's XDG roots.
// Server authorization remains independent of this routing metadata.
var loadOperatorClient = controller.LoadOperatorClient

// Routing seam; the real selector retains all host/bootstrap/authority checks.
var controllerTargetForCommand = selectControllerTarget

func selectControllerTarget(ctx context.Context, cmd *cobra.Command) (controllerTarget, error) {
	if c := currentTriggerClient(ctx); c != nil {
		return c.target(cmd)
	}

	operator, err := loadOperatorClient()
	if err != nil {
		return controllerTarget{}, err
	}
	if operator != nil {
		space := operator.Space
		if f := cmd.Flag("space"); f != nil && f.Changed {
			space = f.Value.String()
		}
		return operatorTarget(operator, space)
	}
	space, err := selectedSpace(cmd)
	if err != nil {
		return controllerTarget{}, err
	}
	if ctx.Value(execViewTargetKey{}) == nil && commandNeedsVMCompatibility(cmd) {
		if err := ensureCommandVMCompatibility(cmd, space); err != nil {
			return controllerTarget{}, err
		}
	}
	return hostTarget(ctx, space)
}

// operatorTarget reaches this box's operator endpoint, for its own space only.
func operatorTarget(operator *controller.OperatorClient, space string) (controllerTarget, error) {
	if space != operator.Space {
		return controllerTarget{}, asUserError(errors.New("box operator is limited to its current space"))
	}
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		return controllerTarget{}, err
	}
	return controllerTarget{Space: space, Operator: true, Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
		dial := func(ctx context.Context) (io.ReadWriteCloser, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", controller.OperatorSocket)
		}
		conn, err := dial(ctx)
		if err != nil {
			return fmt.Errorf("box operator endpoint unavailable: %w", err)
		}
		streams.DialExecMirror = dial
		return controller.Call(ctx, conn, controller.Hello{Protocol: controller.ProtocolVersion, Bundle: identity, Space: space, Generation: operator.Generation}, req, streams)
	}}, nil
}

// hostTarget reaches the space's running controller through its VM bridge;
// it never boots the VM.
func hostTarget(ctx context.Context, space string) (controllerTarget, error) {
	boot, err := checkControllerSpace(ctx, space)
	if err != nil {
		return controllerTarget{}, err
	}
	return controllerTarget{Space: space, DiskID: boot.DiskID, Mounts: boot.Mounts, Call: func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
		return callHostController(ctx, boot, req, streams)
	}}, nil
}

func commandMethod(cmd *cobra.Command) string {
	path := strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
	switch path {
	case "attach":
		return "box.attach"
	}
	return strings.ReplaceAll(path, " ", ".")
}

func controllerCommandFlags(cmd *cobra.Command) map[string][]string {
	flags := map[string][]string{}
	cmd.Flags().Visit(func(flag *pflag.Flag) {
		if slice, ok := flag.Value.(pflag.SliceValue); ok {
			flags[flag.Name] = append([]string{}, slice.GetSlice()...)
		} else {
			flags[flag.Name] = []string{flag.Value.String()}
		}
	})
	return flags
}

// routeControllerCommands replaces execution only; the same Cobra command
// definitions provide flags, help, aliases, argument validation and completion.
func routeControllerCommands(root *cobra.Command) {
	for _, cmd := range root.Commands() {
		routeControllerCommands(cmd)
	}
	baseMethod := commandMethod(root)
	_, ordinary := controllerOperations[baseMethod]
	if root.RunE == nil || (!ordinary && baseMethod != "box.edit" && baseMethod != "account.edit") || strings.HasPrefix(baseMethod, "space.") {
		return
	}
	runLocal := root.RunE
	root.RunE = func(cmd *cobra.Command, args []string) (result error) {
		method := baseMethod
		if (method == "box.template.list" || method == "box.template.show") && currentTriggerClient(cmd.Context()) == nil {
			operator, err := loadOperatorClient()
			if err != nil {
				return err
			}
			if operator == nil {
				return runLocal(cmd, args)
			}
		}
		if method == "box.create" {
			preview, _ := cmd.Flags().GetBool("preview")
			if preview {
				method = templatePreviewMethod
			}
		}
		if method == "box.attach" {
			id, interactive, err := execAttachOptions(cmd)
			if err != nil {
				return err
			}
			if id != "" {
				target, err := controllerTargetForCommand(context.WithValue(cmd.Context(), execViewTargetKey{}, true), cmd)
				if err != nil {
					return err
				}
				return callExecAttachment(cmd, target, args[0], id, interactive)
			}
		}
		if cliRoutedOutcome(cmd, method) {
			defer func() { result = cliFinishCommand(result, strings.ReplaceAll(method, ".", " ")+" completed") }()
		}
		if f := cmd.Flag("all-spaces"); f != nil && f.Value.String() == "true" {
			return controllerAllSpaces(cmd, method)
		}
		target, err := controllerTargetForCommand(cmd.Context(), cmd)
		if err != nil {
			return err
		}
		if target.Operator && !strings.HasPrefix(method, "box.") {
			return asUserError(errors.New("this operator endpoint grants only box commands"))
		}
		if cliRoutedOutcome(cmd, method) {
			// Only commands that log an outcome name their space: data,
			// raw exec/attach and dry-run output stay free of records.
			cliUsingSpace(target.Space)
		}
		if method == "box.edit" || method == "account.edit" {
			return editThroughController(cmd, target, method, args)
		}
		req := controller.Request{ID: rand.Text(), Method: method, Space: target.Space, Args: append([]string(nil), args...), Dash: cmd.ArgsLenAtDash(), Flags: map[string][]string{}}
		req.Cwd, err = os.Getwd()
		if err != nil {
			return err
		}
		if err := presentRequest(&req, target); err != nil {
			return err
		}
		req.Flags = controllerCommandFlags(cmd)
		if !target.Operator {
			if err := expandControllerPaths(&req, target.DiskID, target.Mounts...); err != nil {
				return err
			}
		}
		if method == "account.auth.import" {
			file, _ := cmd.Flags().GetString("file")
			dir, _ := cmd.Flags().GetString("anthropic-dir")
			doc, err := prepareAuthImport(args, file, dir, target.Space)
			if err != nil {
				return err
			}
			req.Payload, err = json.Marshal(doc)
			if err != nil {
				return err
			}
			delete(req.Flags, "file")
			delete(req.Flags, "anthropic-dir")
			cliInfo(logging.Host, "importing %s", doc.Source)
		}
		if method == "account.secret.set" {
			if err := prepareControllerSecret(cmd, &req); err != nil {
				return err
			}
		}
		if method == "box.copy" {
			from, _ := cmd.Flags().GetString("from-space")
			if from != "" && from != target.Space {
				if target.Operator {
					return asUserError(errors.New("box operators cannot copy across spaces"))
				}
				source, err := checkControllerSpace(cmd.Context(), from)
				if err != nil {
					return err
				}
				var raw bytes.Buffer
				get := controller.Request{ID: rand.Text(), Method: "box.copy-source", Space: from, Args: args[:1], Dash: -1}
				if err := callHostController(cmd.Context(), source, get, controller.ClientIO{Out: &raw, Err: cmd.ErrOrStderr()}); err != nil {
					return err
				}
				// The source controller's document travels unchanged.
				req.Payload = raw.Bytes()
			}
		}
		if err := reviewTeamBoxSetup(cmd, target, &req); err != nil {
			return err
		}
		err = callControllerTerminal(cmd, target, req)
		if method == "box.logs" && controllerReadLost(err) {
			err = withStoppedSpaceHint(err, observeStoppedSpace(cmd.Context(), target))
		}
		return err
	}
}

// Environment and stdin belong to the caller. Transport secrets in the private
// request payload, never in remote argv or the controller's root environment.
func prepareControllerSecret(cmd *cobra.Command, req *controller.Request) error {
	if len(req.Args) != 2 {
		return errors.New("account and secret key are required")
	}
	fromEnv, _ := cmd.Flags().GetString("from-env")
	value, err := readCredentialValue(cmd, fromEnv, req.Args[1])
	if err != nil {
		return asUserError(err)
	}
	if len(value) > controller.MaxDocument {
		return asUserError(errors.New("secret exceeds size limit"))
	}
	req.Payload, err = json.Marshal(controllerSecret{Value: value})
	delete(req.Flags, "from-env")
	return err
}

func expandControllerPaths(req *controller.Request, diskID string, grants ...spaceconfig.Mount) error {
	identity := &spaceconfig.Config{AccountDiskID: diskID}
	canonicalize := func(raw string) (string, error) {
		path, _, err := canonicalizeTypedPath(raw, grants...)
		if err != nil {
			return "", err
		}
		// Match space-grant validation in the host namespace. The Linux worker
		// cannot resolve host aliases such as macOS's /var -> /private/var.
		// Worker-side protected-path and live-grant checks still apply.
		if err := rejectSpaceHostPath(path, identity); err != nil {
			return "", err
		}
		return path, nil
	}
	for i, raw := range req.Flags["workdir"] {
		if raw == "" {
			continue
		}
		path, err := canonicalize(raw)
		if err != nil {
			return err
		}
		req.Flags["workdir"][i] = path
	}
	for i, raw := range req.Flags["mount"] {
		if raw == "" || strings.HasPrefix(raw, tmpfsMountPrefix) {
			continue // a tmpfs names no host path; the worker parses it
		}
		source, rest, ok := strings.Cut(raw, ":")
		if !ok {
			return asUserError(errors.New("mount requires source:target[:ro]"))
		}
		path, err := canonicalize(source)
		if err != nil {
			return err
		}
		req.Flags["mount"][i] = path + ":" + rest
	}
	return nil
}

func editThroughController(cmd *cobra.Command, target controllerTarget, method string, args []string) error {
	var raw bytes.Buffer
	req := controller.Request{ID: rand.Text(), Method: method + ".get", Space: target.Space, Args: args, Dash: -1}
	if err := target.Call(cmd.Context(), req, controller.ClientIO{Out: &raw, Err: cmd.ErrOrStderr()}); err != nil {
		return err
	}
	var doc editDocument
	if err := decodeBoundedJSON(&raw, &doc, 2*controller.MaxDocument); err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "yoloctl-edit-*.yaml")
	if err != nil {
		return err
	}
	path := tmp.Name()
	retain := false
	defer func() {
		if !retain {
			_ = os.Remove(path)
		}
	}()
	if _, err := tmp.Write(doc.Data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	var edited []byte
	if err = runEditor(cmd.Context(), path); err == nil {
		edited, err = safepath.ReadFile(filepath.Dir(path), filepath.Base(path), controller.MaxDocument)
	}
	if err != nil {
		if method == "box.edit" {
			if info, statErr := os.Lstat(path); statErr == nil && info.Mode().IsRegular() {
				if left, readErr := safepath.ReadFile(filepath.Dir(path), filepath.Base(path), controller.MaxDocument); readErr != nil || !bytes.Equal(left, doc.Data) {
					retain = true
					return fmt.Errorf("edits kept at %s: %w", path, err)
				}
			}
		}
		return err
	}
	if bytes.Equal(edited, doc.Data) {
		cliInfo(logging.Host, "no changes")
		return nil
	}
	if method == "box.edit" && !target.Operator {
		doc.Workdir, err = resolveEditedWorkdir(doc.Data, edited, target.DiskID, target.Mounts...)
		if err == nil {
			doc.Mounts, err = resolveEditedMounts(doc.Data, edited, target.DiskID, target.Mounts...)
		}
		if err != nil {
			retain = true
			return fmt.Errorf("edits kept at %s: %w", path, err)
		}
	}
	doc.Data = edited
	payload, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	req.ID, req.Method, req.Payload = rand.Text(), method+".apply", payload
	if err := reviewTeamBoxSetup(cmd, target, &req); err != nil {
		retain = true
		return fmt.Errorf("edits kept at %s: %w", path, err)
	}
	if err := target.Call(cmd.Context(), req, controller.ClientIO{Out: cmd.OutOrStdout(), Err: cmd.ErrOrStderr()}); err != nil {
		retain = true
		if exit := knownMissingBoxExit(err); exit != nil && otherBoxStreamErrors(err, exit, nil) == nil {
			cliNotice(logging.Host, "edits kept at %s", path)
			return exit
		}
		return fmt.Errorf("edits kept at %s: %w", path, err)
	}
	return nil
}

var runAttachedView = tui.RunAttached

func managedBoxName(req controller.Request) string {
	switch req.Method {
	case "box.copy":
		if len(req.Args) > 1 {
			return req.Args[1]
		}
	default:
		if len(req.Args) > 0 {
			return req.Args[0]
		}
	}
	return "BOX"
}

func managedDetachHint(req controller.Request) string {
	return fmt.Sprintf("detached — the session keeps running; reattach: yoloctl box attach %s --space %s", managedBoxName(req), req.Space)
}

// reportClientDetached explains an attach client that a signal ended before
// its setup handed off. It is never an uncertain outcome: nothing fences and
// nothing is retried. The error keeps its distinct exit status.
func reportClientDetached(cmd *cobra.Command, req controller.Request, err error) error {
	var detached *controller.ClientDetached
	if !errors.As(err, &detached) {
		return err
	}
	cmd.SilenceErrors = true
	name := managedBoxName(req)
	if detached.Owned {
		cliNotice(logging.Session, "%v; nothing is retried\ncheck: yoloctl box session %s --space %s\nreattach: yoloctl box attach %s --space %s",
			err, name, req.Space, name, req.Space)
	} else {
		cliNotice(logging.Session, "%v; nothing is retried", err)
	}
	return err
}

// readsPipedInput names the commands whose worker reads piped input. For every
// other one it belongs to the caller: a shell loop's list of boxes, or the keys
// for a pager. A terminal always sends its input: Ctrl+C is a key there.
func readsPipedInput(req controller.Request) bool {
	switch req.Method {
	case "box.exec", "box.attach":
		return true
	case "box.recreate": // its question
		return !flagTrue(req.Flags, "force")
	case "account.destroy": // its question
		return !flagTrue(req.Flags, "force") && !flagTrue(req.Flags, "yes")
	}
	return false
}

func callControllerTerminal(cmd *cobra.Command, target controllerTarget, req controller.Request) (result error) {
	passthrough, _ := cmd.Flags().GetBool("passthrough")
	if chatView, _ := cmd.Flags().GetBool(chatViewFlag); chatView {
		if _, holder := chatAttachExpected(cmd); holder == "" {
			return asUserError(errors.New("--chat-view needs an exact session"))
		}
		return callControllerChatView(cmd, target, req)
	}
	boxUse, _ := cmd.Flags().GetBool("box-use")
	if boxUse {
		if passthrough {
			return asUserError(errors.New("--box-use and --passthrough are mutually exclusive"))
		}
		return callControllerBoxUse(cmd, target, req)
	}
	noAttach, _ := cmd.Flags().GetBool("no-attach")
	manifestOnly, _ := cmd.Flags().GetBool("manifest-only")
	if controller.ManagedSessionMethod(req.Method) && !passthrough && !noAttach && !manifestOnly && os.Getenv("YOLOCTL_TUI") != "1" && os.Getenv(termio.ViewFDEnv) == "" && stdinIsTerminal(cmd.InOrStdin()) && term.IsTerminal(int(os.Stdout.Fd())) {
		req.Flags = maps.Clone(req.Flags)
		if req.Flags == nil {
			req.Flags = map[string][]string{}
		}
		req.Flags["space"] = []string{req.Space}
		args, err := controllerCommandArgs(newRootCmd(), req)
		if err != nil {
			return err
		}
		var signals chan int
		if req.Method == "box.attach" {
			// The client answers a first signal: its setup may go on. A second
			// one cancels, as any signal does for the other commands.
			signals = make(chan int, 1)
			defer forwardCommandSignals(cmd.Context(), signals)()
		}
		detached, err := runAttachedView(cmd.Context(), signals, req.Space, args)
		var status interface{ ExitCode() int }
		if errors.As(err, &status) && status.ExitCode() >= 0 {
			err = &controller.ExitError{Status: status.ExitCode(), Message: err.Error()}
		}
		if detached {
			cliNotice(logging.Session, "%s", managedDetachHint(req))
		}
		return err
	}
	// The recreate offer runs once, on the path that sends this request
	// (the standalone view above re-enters here as its child), before any
	// reader, view or raw mode starts.
	if box, kind, ok := boxRecreateOffer(req); ok {
		if err := offerRecreate(cmd, target, box, kind, req.Flags); err != nil {
			return err
		}
	}
	if box, apply, ok := boxLegacyRecreateOffer(req); ok && recreateOfferInteractive(cmd) {
		// A policy apply refuses only a running pre-native box (it stops it
		// first): it is offered only when it was read running before.
		if !apply || legacyRuntimeRunning(cmd, target, box) {
			// Registered before raw mode and the reader: it runs after both
			// are released, once the refusal has been printed.
			defer func() {
				result = offerLegacyRecreate(cmd, target, box, req.Flags, result)
			}()
		}
	}
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	op, known := controllerOperations[req.Method]
	ordinaryRead := known && !op.Mutates && req.Method != "box.logs"
	if !target.Operator {
		prefs, err := config.LoadTUI()
		if err != nil {
			return err
		}
		req.Session = &controller.SessionPreferences{RingBytes: prefs.Session.RingBufferBytes, TitleTemplate: prefs.GetBoxTitleTemplate(), AgentIcons: prefs.AgentIconGlyphs(), Terminal: termio.CurrentTerminalIdentity()}
	}
	view, err := termio.InheritedView()
	if err != nil {
		return err
	}
	if view != nil {
		defer func() { _ = view.Close() }()
	}
	req.Term = os.Getenv("TERM")
	errOut := cmd.ErrOrStderr()
	streams := controller.ClientIO{In: cmd.InOrStdin(), Out: cmd.OutOrStdout(), Err: errOut}
	processStderr := errOut == io.Writer(os.Stderr)
	if processStderr {
		streams.Log = controller.HostLogSink()
		if v := stepview.Current(); v != nil {
			streams.Err = v.Writer(os.Stderr)
		}
	}
	if view != nil && !passthrough && controller.ManagedSessionMethod(req.Method) {
		req.View = true
		streams.View = view
	}
	if req.Method == "account.secret.set" {
		streams.In = nil // already captured locally; no terminal or second read
	}
	if _, ok := localTerminal(streams.In); ok {
		req.Terminal = true
		req.HostTerminal = !req.View && os.Getenv("YOLOCTL_TUI") != "1"
	}
	if !target.Operator && os.Getenv("YOLOCTL_TUI") != "1" && term.IsTerminal(int(os.Stdout.Fd())) {
		prefs, err := config.LoadTUI()
		if err != nil {
			return err
		}
		noticeLog := logging.Logger()
		if !processStderr {
			// Match relayed records: a caller-selected error writer gets
			// plain records rather than the process terminal's formatting.
			noticeLog = prettylog.New(errOut, logging.Presentation(prettylog.Options{Format: prettylog.FormatPlain, Verbosity: logging.Verbosity()}))
		}
		filter := termio.NewOSC52Filter(streams.Out, func(event termio.OSC52) {
			sequence, notice := termio.EvaluateOSC52(event, prefs.ClipboardEnabled())
			if sequence != "" {
				_, _ = io.WriteString(cmd.OutOrStdout(), sequence)
			}
			if notice != "" {
				noticeLog.Slog().Warn(notice, prettylog.Actor(logging.Session))
			}
		})
		defer func() { _ = filter.Flush() }()
		streams.Out = filter
	}
	if err := publishControllerResumeTarget(cmd, target, req); err != nil {
		return err
	}
	err = callWithImageRetry(ctx, cmd, req, streams, func(ctx context.Context, req controller.Request, streams controller.ClientIO) error {
		return callOnTerminal(ctx, cmd, target, req, streams, ordinaryRead)
	})
	var remote *controller.ExitError
	if errors.As(err, &remote) && remote.Message == "" {
		// The shared remote CLI has already printed its error. Preserve the
		// status without adding a second generic "command exited" message.
		cmd.SilenceErrors = true
	}
	return err
}

// localTerminal returns in when a person is at it and at stdout.
func localTerminal(in io.Reader) (*os.File, bool) {
	input, ok := in.(*os.File)
	return input, ok && term.IsTerminal(int(input.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// callOnTerminal sends one request. The terminal's raw mode, its reader, the
// copy of the view and the forwarded signals last as long as the request: a
// question that follows it is asked on an ordinary terminal, where Enter
// answers and Ctrl+C ends.
func callOnTerminal(ctx context.Context, cmd *cobra.Command, target controllerTarget, req controller.Request, streams controller.ClientIO, ordinaryRead bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errOut := cmd.ErrOrStderr()
	processStderr := errOut == io.Writer(os.Stderr)
	if !ordinaryRead {
		signals := make(chan int, 4)
		streams.Signals = signals
		defer forwardCommandSignals(ctx, signals)()
		if req.View && req.Method == "box.attach" {
			defer forwardDetachRequests(signals)()
		}
	}
	if view, ok := streams.View.(*os.File); ok {
		// The client closes its view with the request; a retry needs it again.
		own, err := termio.CopyView(view)
		if err != nil {
			return err
		}
		defer func() { _ = own.Close() }()
		streams.View = own
	}
	input, terminal := localTerminal(streams.In)
	if ordinaryRead || !terminal && !readsPipedInput(req) {
		streams.In = nil
	}
	if terminal {
		fd := int(input.Fd())
		cols, rows, err := term.GetSize(fd)
		if err != nil {
			return err
		}
		req.Cols, req.Rows = uint16(cols), uint16(rows)
		if ordinaryRead {
			// A read has no interactive input, so keep Ctrl+C local while
			// passing the worker PTY's output and resize messages through.
			restore, err := termio.MakeRawWithSignals(fd)
			if err != nil {
				return err
			}
			defer func() { _ = restore() }()
		} else {
			old, err := term.MakeRaw(fd)
			if err != nil {
				return err
			}
			defer func() { _ = term.Restore(fd, old) }()
		}
		// MakeRaw disables the terminal's LF -> CRLF output processing too.
		// Preparation/CLI diagnostics are plain text; session stdout and the
		// private view already carry their own terminal bytes and must bypass
		// this adapter. Redirected stderr must retain its original bytes.
		// Relayed log records follow the same rule: the steps block writes
		// CRLF itself; otherwise the process Logger is routed through the
		// adapter while the terminal is raw.
		if writerIsTerminal(errOut) {
			raw := &rawTerminalStderr{out: errOut}
			if v := stepview.Current(); v != nil && processStderr {
				streams.Err = v.Writer(raw)
			} else {
				streams.Err = raw
				if processStderr {
					defer logging.Logger().Route(raw, nil)()
				}
			}
		}
		if !ordinaryRead {
			reader, err := cancelreader.NewReader(input)
			if err != nil {
				return err
			}
			defer func() { reader.Cancel(); _ = reader.Close() }()
			streams.In = reader
		}
		sizes := make(chan controller.Size, 1)
		streams.Resize = sizes
		winch := make(chan os.Signal, 1)
		signal.Notify(winch, syscall.SIGWINCH)
		defer signal.Stop(winch)
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-winch:
					cols, rows, err := term.GetSize(int(input.Fd()))
					if err != nil {
						continue
					}
					select {
					case <-sizes:
					default:
					}
					select {
					case sizes <- controller.Size{Cols: uint16(cols), Rows: uint16(rows)}:
					default:
					}
				}
			}
		}()
	}
	closeViews := func() error { return nil }
	if req.Method == "box.logs" {
		closeViews = viewBoxLogs(&streams, cmd.OutOrStdout(), errOut, req.Terminal)
	}
	if terminal && !ordinaryRead {
		if err := setSetupInput(ctx, termio.InputRead); err != nil {
			return err
		}
		// Pause before the deferred restore of cooked terminal settings.
		defer func() { _ = setSetupInput(ctx, termio.InputHold) }()
	}
	err := target.Call(ctx, req, streams)
	return errors.Join(err, closeViews())
}

// Only typed controller evidence that both job and request lacked permission
// enables a human retry. Every yes sends a new request through normal routing.
func callWithImageRetry(ctx context.Context, cmd *cobra.Command, req controller.Request, streams controller.ClientIO, call func(context.Context, controller.Request, controller.ClientIO) error) error {
	for {
		err := reportClientDetached(cmd, req, call(ctx, req, streams))
		var interrupted *controller.ImageInterrupted
		if !errors.As(err, &interrupted) || !interrupted.Retryable || ctx.Err() != nil {
			return err
		}
		if !stdinIsTerminal(cmd.InOrStdin()) || !writerIsTerminal(cmd.OutOrStdout()) {
			return err
		}
		again, promptErr := promptYesNo(ctx, "retry? [y/N]: ", cmd.InOrStdin(), cmd.ErrOrStderr())
		if promptErr != nil {
			return errors.Join(err, promptErr) // the reason of the interrupted build stays
		}
		if !again {
			return err
		}
		req.ID = rand.Text()
	}
}
func writerIsTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}
