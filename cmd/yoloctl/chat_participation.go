package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/spf13/cobra"
)

type chatParticipationRequest struct {
	Box      string             `json:"box"`
	Client   string             `json:"client"`
	Expected *chatConnectTarget `json:"expected,omitempty"`
}

// This acknowledges one named client action, not the box's entire presence or
// an agent's wake harness. Membership and credentials are unchanged.
type chatParticipationResult struct {
	RoomID   string `json:"room_id"`
	MemberID string `json:"member_id"`
	BoxID    string `json:"box_id"`
	Box      string `json:"box"`
	Client   string `json:"client"`
	Action   string `json:"action"`
	stateDir string
	invites  bool
}

func addChatParticipationCommands(parent *cobra.Command) {
	for _, action := range []string{"connect", "disconnect"} {
		short := "Connect a named AIRC client in an enrolled box"
		if action == "disconnect" {
			short = "Disconnect a named AIRC client in an enrolled box"
		}
		cmd := &cobra.Command{
			Use:   action + " BOX",
			Short: short,
			Long:  "Explicitly " + action + " one named AIRC client in a running enrolled box using its private managed config. Enrollment, credentials and other named clients are unchanged. This does not start or recreate a box, arm an agent wake listener, send a message or automatically reconnect. Inspect after an uncertain reply before trying another action.",
			Args:  cobra.ExactArgs(1),
		}
		cmd.Flags().String("client", defaultChatClient, "Named AIRC client for this action (1–32 ASCII letters, digits, underscores or hyphens)")
		cmd.Flags().Bool("json", false, "Print the acknowledged named-client action as JSON")
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			client, _ := cmd.Flags().GetString("client")
			input := chatParticipationRequest{Box: args[0], Client: client}
			if err := validateChatParticipationRequest(input); err != nil {
				return err
			}
			var result chatParticipationResult
			if err := callChatControllerInto(cmd.Context(), cmd, "chat."+action, input, &result); err != nil {
				return err
			}
			jsonOutput, _ := cmd.Flags().GetBool("json")
			if jsonOutput {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
			}
			cliInfo(logging.Chat, "%s acknowledged for client %q in box %q; enrollment is unchanged.", result.Action, result.Client, result.Box)
			return nil
		}
		parent.AddCommand(cmd)
	}
}

func validateChatParticipationRequest(input chatParticipationRequest) error {
	if err := validateAgentboxName(input.Box); err != nil {
		return err
	}
	if len(input.Client) < 1 || len(input.Client) > 32 {
		return errors.New("client names use 1–32 ASCII letters, digits, underscores or hyphens")
	}
	for _, c := range []byte(input.Client) {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return errors.New("client names use 1–32 ASCII letters, digits, underscores or hyphens")
		}
	}
	return nil
}

func runControllerChatParticipation(ctx context.Context, req controller.Request, out, notice io.Writer) (_ bool, outcome error) {
	if req.Method != "chat.connect" && req.Method != "chat.disconnect" {
		return false, nil
	}
	if len(req.Args) != 0 || len(req.Flags) != 0 || req.Terminal || req.View || req.Session != nil {
		return true, errors.New("chat participation accepts only a typed payload")
	}
	var input chatParticipationRequest
	if err := decodeBoundedJSON(bytes.NewReader(req.Payload), &input, 4096); err != nil {
		return true, errors.New("invalid chat participation request")
	}
	if err := validateChatParticipationRequest(input); err != nil {
		return true, err
	}
	if input.Expected != nil && (req.Method != "chat.connect" || input.Expected.Box != input.Box ||
		input.Expected.Space != req.Space || input.Expected.State != boxstate.RuntimeRunning || !validChatConnectRun(input.Expected.Run)) {
		return true, errors.New("invalid enrolled connection target")
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return true, err
	}
	release, err := spacelock.Acquire(ctx, req.Space, true)
	if err != nil {
		return true, err
	}
	defer release()
	defer completeBeforeUnlock(ctx, &outcome, nil)
	if err := checkOperatorChatRuntime(ctx, req.Method, chatRuntimeRequest{}, store); err != nil {
		return true, err
	}
	r, err := store.Load()
	if err != nil {
		return true, err
	}
	begin := func(member managedchat.Member) error {
		return controller.BeginScopedEffects(ctx, chatIntent("", member.Name))
	}
	result, err := applyChatParticipation(ctx, req.Space, store, r, input, req.Method[len("chat."):], notice, begin)
	if err != nil {
		return true, err
	}
	return true, json.NewEncoder(out).Encode(result)
}

var requireChatParticipationServerFn = requireChatParticipationServer

// applyChatParticipation runs one named-client action under the caller's
// native space lock: the explicit chat connect/disconnect RPC, or the one
// connect a box start gives an enrolled participant. begin runs before the
// first effect.
func applyChatParticipation(ctx context.Context, space string, store managedchat.Store, r *managedchat.Room, input chatParticipationRequest, action string, notice io.Writer, begin func(managedchat.Member) error) (chatParticipationResult, error) {
	var result chatParticipationResult
	ctx = container.WithExpectedRuns(ctx)
	if target := input.Expected; target != nil {
		if target.Space != space || target.DiskID != store.DiskID || !target.matchesMembership(r, input.Box) {
			return result, enrollmentTargetChanged(input.Box)
		}
		container.ExpectedRunsFrom(ctx).Expect(input.Box, target.Run)
	}
	if err := requireServiceChatRoom(space, store, r); err != nil {
		return result, err
	}
	boxes, err := newBoxStateResolver().ResolveSpace(ctx, space, boxstate.RuntimeInventory)
	if err != nil {
		return result, fmt.Errorf("%w; inspect yoloctl box show %s --space %s and yoloctl chat status --space %s --json before changing the named client", err, input.Box, space, space)
	}
	cfg, member, err := resolveChatParticipant(r, boxes, input.Box)
	if err != nil {
		if input.Expected != nil && !chatEnrollmentStateMatches(*input.Expected, boxes) {
			return result, enrollmentTargetChanged(input.Box)
		}
		return result, err
	}
	if target := input.Expected; target != nil && cfg.ID != target.BoxID {
		return result, enrollmentTargetChanged(input.Box)
	}
	details, err := container.New(space).Inspect(ctx, cfg.Name)
	if target := input.Expected; target != nil {
		if err := checkEnrolledConnectRun(*target, details, err); err != nil {
			return result, err
		}
		ctx = context.WithValue(ctx, enrolledConnectRunKey{}, *target)
	}
	if err != nil {
		return result, err
	}
	if !details.Running {
		return result, errors.New("participant box stopped; start it explicitly before changing its named client")
	}
	// Each exec assumes this run; runManagedChatExec compares before it. A
	// run the operation started itself stays the expected one.
	container.ExpectedRunsFrom(ctx).ExpectIfUnset(cfg.Name, container.RunOf(details))
	if err := agentbox.VerifyChatRuntime(cfg, details); err != nil {
		if input.Expected != nil {
			return result, err
		}
		return result, fmt.Errorf("participant binds are not ready; inspect chat status and explicitly recreate the box if needed: %w", err)
	}
	if action == "connect" {
		if err := requireChatParticipationServerFn(ctx, store, r, boxes); err != nil {
			return result, err
		}
	}
	result = chatParticipationResult{RoomID: r.ID, MemberID: member.ID, BoxID: member.BoxID, Box: member.Name, Client: input.Client, Action: action}
	if err := begin(member); err != nil {
		return result, err
	}
	configPath, stateDir := agentbox.ChatClientPaths(cfg)
	result.stateDir = stateDir
	result.invites = r.Schema == managedchat.LiveAccessRoomSchema
	err = executeChatParticipation(ctx, cfg, result, configPath, stateDir, runManagedChatExec, notice)
	var changed chatEnrollmentTargetChanged
	if errors.As(err, &changed) {
		return result, enrollmentTargetChanged(changed.box)
	}
	return result, err
}

type enrolledConnectRunKey struct{}

// errNotChatParticipant marks a started box that is not an active enrolled
// participant of the space's room: it has nothing to connect.
var errNotChatParticipant = errors.New("box is not an enrolled chat participant")

// chatRoomUnanswered marks a room server that did not answer its status
// request; its text is the transport's own.
type chatRoomUnanswered struct{ error }

func (e chatRoomUnanswered) Unwrap() error { return e.error }

// connectStartedChatParticipantFn is the start's chat connect; tests replace it.
var connectStartedChatParticipantFn = connectStartedChatParticipant

// connectStartedChatParticipant gives a box this command has just started
// one connect of its named space client, before its managed agent starts,
// when the box is an active enrolled participant. It runs under the start's
// box and space locks and never fails the start: the started box stays
// usable and the service's reason and remedy are shown once. Two minutes is
// the fail-safe for a room or box that never answers when nothing else ends
// the wait; the start's own cancellation ends it first.
func connectStartedChatParticipant(ctx context.Context, cfg *agentbox.Config, notice io.Writer) {
	if !spaceenv.Native() {
		return
	}
	publishStartedChatRole(ctx, cfg)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	err := connectStartedChatClient(ctx, cfg, notice)
	teamOutcome(ctx).client(err)
	if warning := startChatConnectWarning(cfg, err); warning != "" {
		cliWarn(logging.Chat, "%s", warning)
	}
}

// connectStartedChatClient is a test seam for the connect of a started box.
var connectStartedChatClient = connectChatParticipantOnStart

// publishStartedChatRole makes the room name a started operator box before its
// client connects: AIRC grants operator mode only when a client joins. A
// failure never stops the connect. The operation's own synchronization still
// runs at its end: it does nothing if this one succeeded, and it returns a
// failure that is left (chatRoleOutcome).
func publishStartedChatRole(ctx context.Context, cfg *agentbox.Config) {
	if enabled, err := agentbox.OperatorEnabled(cfg); err != nil || !enabled {
		return // the synchronization at the end reports an invalid grant
	}
	if err := syncNativeChatRolesFn(ctx, cfg.Space); err != nil && ctx.Value(chatRoleOutcomeKey{}) == nil {
		cliWarn(logging.Chat, "%v", err) // no synchronization at an end reports it
	}
}

// startChatConnectWarning is the one line a start shows when its connect
// failed: preserve the service's remedy, and give explicit connect advice
// after a confirmed stopped client or an unanswered room.
func startChatConnectWarning(cfg *agentbox.Config, err error) string {
	if err == nil || errors.Is(err, errNotChatParticipant) {
		return ""
	}
	var unanswered chatRoomUnanswered
	if errors.As(err, &unanswered) {
		return fmt.Sprintf("box %s started, but the chat room did not answer, so its client %q is not connected: %v; once the room is available run yoloctl chat connect %s --space %s", cfg.Name, defaultChatClient, err, cfg.Name, cfg.Space)
	}
	var stopped chatConnectStopped
	if errors.As(err, &stopped) {
		return fmt.Sprintf("box %s started, but its chat client %q is stopped: %v; run yoloctl chat connect %s --client %s --space %s", cfg.Name, defaultChatClient, err, cfg.Name, defaultChatClient, cfg.Space)
	}
	var uncertain chatConnectUncertain
	if errors.As(err, &uncertain) {
		return fmt.Sprintf("box %s started, but whether its chat client %q connected is unknown: %v; inspect airc status %s in the box before another action", cfg.Name, defaultChatClient, err, defaultChatClient)
	}
	return fmt.Sprintf("box %s started, but its chat client %q is not connected: %v", cfg.Name, defaultChatClient, err)
}

// chatStartParticipant reports whether a started box is an active enrolled
// participant of the room; the room server is not.
func chatStartParticipant(r *managedchat.Room, name string) bool {
	return r != nil && name != r.Server.Name && slices.ContainsFunc(r.Members, func(m managedchat.Member) bool { return !m.Revoked && m.Name == name })
}

// defaultChatClient is the named AIRC client a box's agent uses.
const defaultChatClient = "space"

func connectChatParticipantOnStart(ctx context.Context, cfg *agentbox.Config, notice io.Writer) error {
	store, err := controller.NativeChatStore()
	if err != nil {
		return err
	}
	r, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		return errNotChatParticipant
	}
	if err != nil {
		return err
	}
	if !chatStartParticipant(r, cfg.Name) {
		return errNotChatParticipant
	}
	input := chatParticipationRequest{Box: cfg.Name, Client: defaultChatClient}
	// The start's own effect checkpoint already covers this box. Its
	// diagnostics stay with the uncertain outcome below, shown once.
	var diagnostics bytes.Buffer
	result, err := applyChatParticipation(ctx, cfg.Space, store, r, input, "connect", &diagnostics, func(managedchat.Member) error { return nil })
	return settleStartedChatConnect(ctx, cfg, result.stateDir, diagnostics.String(), err, runManagedChatExec)
}

// A named-client action without an acknowledgement has one status observation
// before deciding whether the start needs a remedy. It never reconnects here.
func settleStartedChatConnect(ctx context.Context, cfg *agentbox.Config, stateDir, diagnostics string, err error, exec chatParticipantExec) error {
	var unacknowledged chatClientUnacknowledged
	if !errors.As(err, &unacknowledged) {
		return err
	}
	if projectionErr := agentbox.ValidateChatDeclaration(cfg); projectionErr != nil {
		return chatConnectUncertain{errors.Join(err, projectionErr)}
	}
	state := chatClientStatus(ctx, cfg, defaultChatClient, stateDir, exec)
	if state == chatClientIsConnected {
		return nil
	}
	if state == chatClientIsStopped {
		// The observation fulfilled the original inspect instruction.
		err = unacknowledged.Unwrap()
	}
	if detail := strings.TrimSpace(diagnostics); detail != "" {
		err = fmt.Errorf("%w (%s)", err, detail)
	}
	if state == chatClientIsStopped {
		return chatConnectStopped{err}
	}
	return chatConnectUncertain{err}
}

// chatConnectStopped records a confirmed stopped client after a failed
// connect request, with the original transport cause.
type chatConnectStopped struct{ error }

func (e chatConnectStopped) Unwrap() error { return e.error }

// chatConnectUncertain marks an unacknowledged connect whose follow-up
// status could not be read either: the client may or may not be connected.
type chatConnectUncertain struct{ error }

func (e chatConnectUncertain) Unwrap() error { return e.error }

func resolveChatParticipant(r *managedchat.Room, boxes []boxstate.Box, name string) (*agentbox.Config, managedchat.Member, error) {
	var member managedchat.Member
	if r == nil || !r.Prepared || !r.RuntimeEnabled {
		return nil, member, errors.New("run chat ensure before changing participant connections")
	}
	if _, err := chatInventory(boxes); err != nil {
		return nil, member, err
	}
	if name == r.Server.Name {
		return nil, member, errors.New("the managed server uses the human identity; connect an enrolled participant box")
	}
	for _, m := range r.Members {
		if !m.Revoked && m.Name == name {
			member = m
			break
		}
	}
	if member.ID == "" {
		return nil, member, errors.New("box has no active managed chat membership; enroll it explicitly first")
	}
	if err := unreadableBox(boxes, name); err != nil {
		return nil, member, err
	}
	for _, box := range boxes {
		if box.Name != name {
			continue
		}
		if box.Config == nil || box.Config.ID != member.BoxID {
			return nil, member, errors.New("participant declaration identity changed; revoke the old member before enrolling a reused name")
		}
		if box.Container == nil || box.Runtime != boxstate.RuntimeRunning {
			return nil, member, errors.New("participant box is not running; start it explicitly before changing its named client")
		}
		return box.Config, member, nil
	}
	return nil, member, errors.New("participant declaration is missing")
}

func requireChatParticipationServer(ctx context.Context, store managedchat.Store, r *managedchat.Room, _ []boxstate.Box) error {
	space := spaceenv.Current().Space
	if err := requireServiceChatRoom(space, store, r); err != nil {
		return err
	}
	proof, err := store.Expected(r)
	if err != nil {
		return err
	}
	control, err := chatServiceControl(ctx, space, r)
	if err != nil {
		return err
	}
	applied, err := control.Call(ctx, "status")
	if err != nil {
		return chatRoomUnanswered{err}
	}
	return applied.Matches(proof)
}

type chatParticipantExec func(context.Context, *agentbox.Config, []string, *os.File, io.Writer, io.Writer) error

func executeChatParticipation(ctx context.Context, cfg *agentbox.Config, result chatParticipationResult, configPath, stateDir string, exec chatParticipantExec, notice io.Writer) error {
	if err := validateChatParticipationRequest(chatParticipationRequest{Box: result.Box, Client: result.Client}); err != nil {
		return err
	}
	if result.Action != "connect" && result.Action != "disconnect" {
		return errors.New("unsupported chat participant action")
	}
	if configPath == "" || stateDir == "" {
		return errors.New("managed chat client paths are unavailable")
	}
	var probe bytes.Buffer
	probeNotice := &boundedChatWriter{Out: notice, Remaining: managedchat.ControlLimit}
	if err := exec(ctx, cfg, []string{"/usr/local/bin/airc", "features"}, nil, &boundedChatWriter{Out: &probe, Remaining: managedchat.ControlLimit}, probeNotice); err != nil {
		return err
	}
	var probed managedchat.Features
	if json.Unmarshal(probe.Bytes(), &probed) != nil {
		return errors.New("invalid AIRC participant feature probe")
	}
	if err := probed.Require("client-unix", "named-multiline", "client-presence"); err != nil {
		return err
	}
	if result.Action == "connect" && result.invites {
		if err := probed.Require("client-invites"); err != nil {
			return agentbox.StartRecreateError(cfg, err.Error())
		}
	}
	// The box-local store the image launcher also names, so the box's own
	// airc commands reach this worker under any agent environment.
	argv := []string{"/usr/local/bin/airc", result.Action, "--state-dir", stateDir}
	if result.Action == "connect" {
		argv = append(argv, "--config", configPath)
	}
	// AIRC accepts leading hyphens in client names. The terminator makes the
	// name data, never a flag or a path selected by the caller.
	argv = append(argv, "--", result.Client)
	stdout := &boundedChatWriter{Out: notice, Remaining: managedchat.ControlLimit}
	stderr := &boundedChatWriter{Out: notice, Remaining: managedchat.ControlLimit}
	if err := exec(ctx, cfg, argv, nil, stdout, stderr); err != nil {
		return chatClientUnacknowledged{action: result.Action, cause: err}
	}
	return nil
}

// chatClientUnacknowledged marks a named-client action that ran in the box
// without an acknowledgement; its outcome is uncertain.
type chatClientUnacknowledged struct {
	action string
	cause  error
}

func (e chatClientUnacknowledged) Error() string {
	return fmt.Sprintf("named client %s was not acknowledged; inspect its AIRC status before another action: %v", e.action, e.cause)
}

func (e chatClientUnacknowledged) Unwrap() error { return e.cause }

type chatClientState int

const (
	chatClientUnknown chatClientState = iota
	chatClientIsConnected
	chatClientIsStopped
)

// chatClientStatus reads the box's named client once. AIRC refuses connect
// on a connected client; at a start that refusal is the wanted state. Only
// AIRC's own answer counts: no answer leaves the state unknown.
func chatClientStatus(ctx context.Context, cfg *agentbox.Config, client, stateDir string, exec chatParticipantExec) chatClientState {
	var out bytes.Buffer
	if stateDir == "" {
		return chatClientUnknown
	}
	argv := []string{"/usr/local/bin/airc", "status", "--state-dir", stateDir, "--", client}
	err := exec(ctx, cfg, argv, nil, &boundedChatWriter{Out: &out, Remaining: managedchat.ControlLimit}, io.Discard)
	switch {
	case err == nil && strings.HasPrefix(out.String(), "connected;"):
		return chatClientIsConnected
	case strings.HasPrefix(out.String(), "! session "+client+" is stopped;"),
		err == nil && strings.HasPrefix(out.String(), "stopped;"):
		// The second form is an explicitly disconnected client.
		return chatClientIsStopped
	}
	return chatClientUnknown
}
