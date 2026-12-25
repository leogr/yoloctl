package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/sandbox"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/leogr/yoloctl/internal/sshtransport"
	"github.com/leogr/yoloctl/internal/vmwire"
	"golang.org/x/crypto/ssh"
)

type chatRuntimeRequest struct {
	ServerBox        string `json:"server_box,omitempty"`
	Human            string `json:"human,omitempty"`
	DefaultHuman     string `json:"default_human,omitempty"`
	ExpectedRoom     string `json:"expected_room,omitempty"`
	Box              string `json:"box,omitempty"`
	MemberID         string `json:"member_id,omitempty"`
	Generation       uint64 `json:"generation,omitempty"`
	Connect          bool   `json:"connect,omitempty"`
	Nickname         string `json:"nickname,omitempty"`
	ArtifactMaxBytes int    `json:"artifact_max_bytes,omitempty"`

	backend                 managedchat.ServerBackend // selected by the worker under its native space lock
	newRoomArtifactMaxBytes int
	pairedRoomAccess        bool
}

// chatEnsurePayload alone carries authority for an explicit human open.
// Restart, the person's chat ensure --restart, travels alone.
type chatEnsurePayload struct {
	chatRuntimeRequest
	ExplicitOpen bool `json:"explicit_open,omitempty"`
	Restart      bool `json:"restart,omitempty"`
	ExpectAbsent bool `json:"expect_absent,omitempty"`
}

// chatAttachTargetRequest is chat.attach-target's own payload: the shared
// request (of which only the member may be set) and whether to prove its
// running launch. Only that method decodes it, so every other method's
// strict decoder refuses a launch field in any form.
type chatAttachTargetRequest struct {
	chatRuntimeRequest
	Launch bool `json:"launch,omitempty"`
}

var acquireChatRuntimeLock = spacelock.Acquire

func runControllerChatRuntime(ctx context.Context, req controller.Request, out, notice io.Writer) (_ bool, result error) {
	if req.Method != "chat.ensure" && req.Method != "chat.status" && req.Method != "chat.enroll" && req.Method != "chat.revoke" && req.Method != "chat.nickname" && req.Method != "chat.attach-target" {
		return false, nil
	}
	if len(req.Args) != 0 || len(req.Flags) != 0 || req.Terminal || req.View || req.Session != nil {
		return true, errors.New("managed chat runtime accepts only a typed payload")
	}
	var input chatRuntimeRequest
	var enrollRequest chatEnrollmentRequest
	var launch, explicitOpen, restart, expectAbsent bool
	if len(req.Payload) > 0 {
		var err error
		switch req.Method {
		case "chat.ensure":
			var ensure chatEnsurePayload
			err = decodeBoundedJSON(bytes.NewReader(req.Payload), &ensure, 4096)
			input, explicitOpen, restart, expectAbsent = ensure.chatRuntimeRequest, ensure.ExplicitOpen, ensure.Restart, ensure.ExpectAbsent
		case "chat.enroll":
			enrollRequest, err = decodeChatEnrollment(req.Payload)
			input = enrollRequest.chatRuntimeRequest
		case "chat.attach-target":
			var target chatAttachTargetRequest
			err = decodeBoundedJSON(bytes.NewReader(req.Payload), &target, 4096)
			input, launch = target.chatRuntimeRequest, target.Launch
		default:
			err = decodeBoundedJSON(bytes.NewReader(req.Payload), &input, 4096)
		}
		if err != nil {
			return true, errors.New("invalid managed chat request")
		}
	}
	if expectAbsent && (!currentControllerPrincipal(ctx).Admin() || explicitOpen || restart || input != (chatRuntimeRequest{DefaultHuman: input.DefaultHuman})) {
		return true, errors.New("invalid host chat setup binding")
	}
	if restart {
		if !currentControllerPrincipal(ctx).Admin() {
			return true, chatRestartHostError(req.Space)
		}
		if explicitOpen || input != (chatRuntimeRequest{}) {
			return true, chatRestartMessage(chatRestartOptions)
		}
	}
	if input.ArtifactMaxBytes != 0 {
		if req.Method != "chat.ensure" || explicitOpen || !currentControllerPrincipal(ctx).Admin() {
			return true, errors.New("change the managed chat file limit with yoloctl chat ensure --file-limit on the space host")
		}
		if input != (chatRuntimeRequest{ArtifactMaxBytes: input.ArtifactMaxBytes}) ||
			(input.ArtifactMaxBytes != vmwire.ChatArtifactLimit && input.ArtifactMaxBytes != vmwire.ChatArtifactDefaultLimit) {
			return true, errors.New("use only --file-limit 8MiB or --file-limit 4MiB to change the room's upload limit")
		}
	}
	if input.ExpectedRoom != "" && (explicitOpen || req.Method != "chat.ensure" || input != (chatRuntimeRequest{ExpectedRoom: input.ExpectedRoom}) || layout.ValidateIdentity(input.ExpectedRoom) != nil || !currentControllerPrincipal(ctx).Admin()) {
		return true, errors.New("invalid host chat restore binding")
	}
	if explicitOpen && !currentControllerPrincipal(ctx).Admin() {
		return true, errors.New("explicit managed chat open requires the human host endpoint")
	}
	if req.Method == "chat.status" && input != (chatRuntimeRequest{}) {
		return true, errors.New("chat status takes no mutation fields")
	}
	if req.Method == "chat.attach-target" && (input != (chatRuntimeRequest{MemberID: input.MemberID}) || layout.ValidateIdentity(input.MemberID) != nil) {
		return true, errors.New("chat attach target requires only an immutable member ID")
	}
	if req.Method != "chat.nickname" && input.Nickname != "" {
		return true, errors.New("nickname changes require chat nickname")
	}
	if req.Method == "chat.nickname" && (input.ServerBox != "" || input.Human != "" || input.DefaultHuman != "" || input.Box != "" || input.MemberID != "" || input.Connect || input.Nickname == "") {
		return true, errors.New("chat nickname accepts only nickname and desired generation")
	}
	if input.Connect && req.Method != "chat.enroll" {
		return true, errors.New("connection expectation requires chat enroll")
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return true, err
	}
	if req.Method == "chat.status" {
		status, err := observeManagedChatRead(ctx, req.Space, store)
		if err != nil {
			return true, err
		}
		return true, json.NewEncoder(out).Encode(status)
	}
	if req.Method == "chat.attach-target" {
		target, err := observeChatAttachTarget(ctx, req.Space, store, input.MemberID, launch)
		if err != nil {
			return true, err
		}
		return true, json.NewEncoder(out).Encode(target)
	}
	release, err := acquireChatRuntimeLock(ctx, req.Space, true)
	if err != nil {
		return true, err
	}
	defer release()
	previousRoom, roomErr := store.Load()
	if roomErr != nil && !errors.Is(roomErr, os.ErrNotExist) {
		return true, roomErr
	} else if roomErr != nil && input.ArtifactMaxBytes != 0 {
		return true, fmt.Errorf("create the room first with yoloctl chat ensure --space %s", req.Space)
	}
	if expectAbsent && previousRoom != nil {
		return true, fmt.Errorf("a chat room for this space appeared while you were asked; check it with yoloctl chat status --space %s, then repeat the command", req.Space)
	}
	// A failed role or membership publication after a save withholds the
	// completion checkpoint, at every site below.
	publicationFailed := false
	defer completeBeforeUnlock(ctx, &result, &publicationFailed)
	publishRoles := func(boxes []boxstate.Box, notice io.Writer) error {
		err := synchronizeChatRolesFn(ctx, req.Space, store, boxes, notice)
		publicationFailed = publicationFailed || err != nil
		return err
	}
	if err := checkOperatorChatRuntime(ctx, req.Method, input, store); err != nil {
		return true, err
	}
	// A room on its old server box gets the one remedy, before any role
	// publication, artifact selection, invitation work, restart or start.
	if err := requireServiceChatRoom(req.Space, store, previousRoom); err != nil {
		return true, err
	}
	if restart {
		return true, restartManagedChatService(ctx, req.Space, store, out, notice, publishRoles)
	}
	if req.Method == "chat.ensure" {
		defer func() { result = chatEnsureSilentRemedy(ctx, req.Space, result) }()
	}
	if input.ExpectedRoom != "" {
		room, err := store.Load()
		if err != nil {
			return true, err
		}
		if room.ID != input.ExpectedRoom || !room.Prepared || !room.RuntimeEnabled {
			return true, errors.New("managed chat room changed since the upgrade check")
		}
	}
	boxes, err := newBoxStateResolver().ResolveSpace(ctx, req.Space, boxstate.RuntimeInventory)
	if err != nil {
		return true, err
	}
	inventory, err := chatInventory(boxes)
	if err != nil {
		return true, err
	}
	if req.Method == "chat.ensure" {
		if input.Box != "" || input.MemberID != "" || input.Generation != 0 {
			return true, errors.New("invalid chat ensure fields")
		}
		if err := guardContinuingChatEnsure(ctx, req.Space, previousRoom, input.ArtifactMaxBytes != 0); err != nil {
			return true, err
		}
		input.backend, err = selectChatRoomBackend(ctx, req.Space, store)
		if err != nil {
			return true, err
		}
	}
	intent, err := chatRuntimeIntent(req.Method, input, store)
	if err != nil {
		return true, err
	}
	if err := controller.BeginScopedEffects(ctx, addDesiredImageIntent(ctx, intent)); err != nil {
		return true, err
	}
	if req.Method == "chat.ensure" {
		if input.ArtifactMaxBytes != 0 {
			if err := selectExistingChatArtifactLimit(ctx, req.Space, store, input.ArtifactMaxBytes, inventory); err != nil {
				return true, err
			}
		} else {
			input.newRoomArtifactMaxBytes, err = newChatArtifactLimitFn(ctx, req.Space, store, input.backend)
			if err != nil {
				return true, err
			}
		}
		input.pairedRoomAccess = previousRoom == nil || !previousRoom.RuntimeEnabled && previousRoom.Generation == 1
		importingPreviousRoom := previousRoom != nil && previousRoom.RuntimeEnabled && previousRoom.Generation == 1 &&
			previousRoom.Schema != managedchat.LiveAccessRoomSchema
		if err := requireInstalledChatPairFn(ctx); err != nil {
			return true, err
		}
		if _, err := ensureManagedRoom(store, input, inventory); err != nil {
			return true, err
		}
		if !importingPreviousRoom {
			if err := publishRoles(boxes, io.Discard); err != nil {
				return true, err
			}
		}
		r, err := store.Load()
		if err != nil {
			return true, err
		}
		if err := ensureManagedChatService(ctx, req.Space, store, r, boxes); err != nil {
			return true, err
		}
		if importingPreviousRoom {
			if _, err := publishChatAccessUpgrade(ctx, store, r, boxes, notice, false, false); err != nil {
				return true, err
			}
			r, err = store.Load()
			if err != nil {
				return true, err
			}
			if err := publishRoles(boxes, io.Discard); err != nil {
				return true, err
			}
		}
		if err := store.ClearRevokedProjections(r); err != nil {
			return true, chatPublicationPending(req.Space, err)
		}
	} else {
		if input.ServerBox != "" || input.Human != "" || input.DefaultHuman != "" {
			return true, errors.New("membership operation cannot replace room ownership")
		}
		r, err := store.Load()
		if err != nil {
			return true, err
		}
		if !r.RuntimeEnabled || !r.Prepared {
			return true, errors.New("run chat ensure before changing applied membership")
		}
		generation := input.Generation
		if generation == 0 {
			generation = r.Generation
		}
		switch req.Method {
		case "chat.nickname":
			r, err = store.SetHumanNickname(input.Nickname, generation, inventory)
			if err != nil {
				return true, err
			}
		case "chat.enroll":
			if input.Box == "" || input.MemberID != "" {
				return true, errors.New("chat enroll needs one box")
			}
			unlock, err := agentbox.LockConfig(req.Space, input.Box)
			if err != nil {
				return true, err
			}
			defer unlock()
			outcome, err := enrollBox(ctx, store, r, generation, enrollRequest, inventory, boxes, notice)
			publicationFailed = publicationFailed || outcome.PublicationFailed
			if err != nil {
				if enrollRequest.Review != nil && outcome.Room != nil {
					saved := chatEnrollmentReply{Status: managedchat.Status{Room: outcome.Room}, Target: outcome.Target, Invitations: outcome.Invitations}
					err = errors.Join(err, json.NewEncoder(out).Encode(saved))
				}
				return true, err
			}
			if input.Connect || enrollRequest.Review != nil {
				return true, json.NewEncoder(out).Encode(outcome.chatEnrollmentReply)
			}
			return true, json.NewEncoder(out).Encode(outcome.Status)
		default:
			if input.MemberID == "" || input.Box != "" {
				return true, errors.New("chat revoke requires one box name or member ID")
			}
			// The native space lock is held, so this names the member Revoke
			// resolves again inside its mutation.
			if layout.ValidateIdentity(input.MemberID) == nil {
				r, err = store.RevokeByID(input.MemberID, generation, inventory)
			} else {
				r, err = store.Revoke(input.MemberID, generation, inventory)
			}
			if err != nil {
				return true, err
			}
		}
		if err := publishChatMembership(ctx, store, r, boxes); err != nil {
			publicationFailed = true
			return true, err
		}
	}
	boxes, err = newBoxStateResolver().ResolveSpace(ctx, req.Space, boxstate.RuntimeInventory)
	if err != nil {
		return true, err
	}
	if err := publishRoles(boxes, notice); err != nil {
		return true, err
	}
	status, err := observeManagedChatFn(ctx, store, boxes)
	if err != nil {
		return true, err
	}
	if req.Method == "chat.ensure" {
		if err := store.RemoveLegacyRoleProjections(status.Room); err != nil {
			cliWarn(logging.Chat, "could not remove older role instructions: %v", err)
		}
		if err := inviteImportedMembers(ctx, store, inventory, boxes); err != nil {
			return true, err
		}
		// The room is ready without them, and opening the chat must not fail here.
		if err := inviteMovedMembers(ctx, store, inventory, boxes); err != nil {
			if ctx.Err() != nil {
				return true, err
			}
			cliWarn(logging.Chat, "The boxes are not invited back to their channels yet: %v. Run yoloctl chat ensure --space %s.", err, req.Space)
		}
	}

	return true, json.NewEncoder(out).Encode(status)
}

// enrollOutcome retains the saved member even when its application or a
// subsequent invitation/observation fails. The caller publishes this partial
// outcome and withholds completion when publication failed.
type enrollOutcome struct {
	chatEnrollmentReply
	Room              *managedchat.Room
	PublicationFailed bool
	MembershipApplied bool
}

// enrollBox applies a reviewed enrollment under the caller's space and box
// locks and scoped operation. The room and inventory are the caller's current
// observations, and generation is the generation admitted for the mutation.
func enrollBox(ctx context.Context, store managedchat.Store, room *managedchat.Room, generation uint64, request chatEnrollmentRequest,
	inventory managedchat.Inventory, boxes []boxstate.Box, notice io.Writer) (enrollOutcome, error) {
	var outcome enrollOutcome
	work, err := preflightEnrollmentInvites(ctx, store, room, request, inventory, boxes)
	if err != nil {
		return outcome, err
	}
	outcome.Invitations = work.result()
	outcome.Target, err = admitChatEnrollment(ctx, store, room, generation, request.Box, boxes, inventory, notice)
	if err != nil {
		return outcome, err
	}
	room, err = store.Enroll(managedchat.Box{Name: outcome.Target.Box, ID: outcome.Target.BoxID}, generation, inventory)
	if err != nil {
		return outcome, err
	}
	changed, _ := activeChatMember(room, outcome.Target.Box)
	outcome.Target.MemberID, outcome.Room = changed.ID, room
	if err := publishChatMembership(ctx, store, room, boxes); err != nil {
		outcome.PublicationFailed = true
		return outcome, err
	}
	outcome.MembershipApplied = true
	boxes, err = newBoxStateResolver().ResolveSpace(ctx, store.Space, boxstate.RuntimeInventory)
	if err != nil {
		outcome.PublicationFailed = true
		return outcome, err
	}
	if err := synchronizeChatRolesFn(ctx, store.Space, store, boxes, notice); err != nil {
		outcome.PublicationFailed = true
		return outcome, err
	}
	if outcome.Invitations != nil {
		current, err := store.Load()
		if err != nil {
			return outcome, err
		}
		outcome.Room = current
		if err := work.apply(ctx, store, current, outcome.Target, outcome.Invitations); err != nil {
			return outcome, err
		}
	}
	outcome.Status, err = observeManagedChatFn(ctx, store, boxes)
	if err != nil {
		return outcome, err
	}
	outcome.StateChanged = !chatEnrollmentStateMatches(outcome.Target, boxes)
	return outcome, nil
}

// Desired membership is durable first. A failure leaves explicit pending
// application; retained recovery tokens never imply live enforcement.
func publishChatMembership(ctx context.Context, store managedchat.Store, room *managedchat.Room, boxes []boxstate.Box) error {
	proof, err := store.Render(room)
	if err != nil {
		return chatPublicationPending(store.Space, err)
	}
	if err := applyManagedMembershipFn(ctx, store, room, proof, boxes); err != nil {
		return chatPublicationPending(store.Space, err)
	}
	if err := store.ClearRevokedProjections(room); err != nil {
		return chatPublicationPending(store.Space, err)
	}
	return nil
}

// Resolve the same server/member names that the mutation will use while the
// native lock is held. Payload omissions and immutable IDs are not scopes.
func chatRuntimeIntent(method string, input chatRuntimeRequest, store managedchat.Store) (controller.EffectIntent, error) {
	current, err := store.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return globalIntent, nil
	}
	server := input.ServerBox
	if current != nil {
		server = current.Server.Name
	}
	if server == "" {
		server = managedchat.DefaultBox
	}
	var f footprint
	f.write(chatDomain, boxResource(server))
	switch method {
	case "chat.enroll":
		if validateAgentboxName(input.Box) != nil {
			return globalIntent, nil
		}
		f.write(boxResource(input.Box)) // enrollment persists the box identity
	case "chat.revoke":
		if current == nil {
			return globalIntent, nil
		}
		member, err := current.RevokeTarget(input.MemberID)
		if err != nil {
			return controller.EffectIntent{}, err
		}
		f.write(boxResource(member.Name))
	}
	return f.intent(""), nil
}

func ensureManagedRoom(store managedchat.Store, input chatRuntimeRequest, inventory managedchat.Inventory) (*managedchat.Room, error) {
	if err := inventory.Validate(); err != nil {
		return nil, err
	}
	r, err := store.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	server, human := input.ServerBox, input.Human
	if r != nil {
		if server == "" {
			server = r.Server.Name
		}
		if human == "" {
			human = r.Human.Name
		}
		if server != r.Server.Name || human != r.Human.Name {
			return nil, errors.New("managed chat already has a different room owner configuration")
		}
		if id, ok := inventory.Declarations[server]; ok && id != r.Server.ID {
			return nil, errors.New("managed chat server name belongs to an unrelated declaration")
		}
	} else if human == "" {
		human = input.DefaultHuman
	}
	if human == "" {
		return nil, errors.New("first room creation needs --human NAME")
	}
	if r == nil || !r.Prepared {
		r, err = ensureServiceRoom(store, server, human, inventory, input.backend, input.newRoomArtifactMaxBytes)
		if err != nil {
			return nil, err
		}
	}
	if err := store.Verify(r); err != nil {
		return nil, err
	}
	if !r.RuntimeEnabled {
		if input.pairedRoomAccess && r.Generation == 1 && len(r.Members) == 0 {
			r, err = store.StartRoomWithInvites(r)
			if err != nil {
				return nil, err
			}
		}
		if inventory.Runtime[r.Server.Name] {
			return nil, errors.New("cannot adopt a pre-existing server container")
		}
		r, err = store.EnableRuntime(r.Generation, inventory)
	}
	return r, err
}

func validateManagedServer(cfg *agentbox.Config, r *managedchat.Room) error {
	return agentbox.ValidateChatServer(cfg, r.Server)
}

// applyManagedMembershipFn and observeManagedChatFn are the managed server's
// membership application and the status read after a chat mutation; tests
// substitute the server.
var (
	applyManagedMembershipFn = applyManagedMembership
	observeManagedChatFn     = observeManagedChat
)

func applyManagedMembership(ctx context.Context, store managedchat.Store, r *managedchat.Room, want managedchat.Rendered, _ []boxstate.Box) error {
	if err := requireServiceChatRoom(store.Space, store, r); err != nil {
		return err
	}
	return reloadChatService(ctx, spaceenv.Current().Space, store, r, want)
}

// A dead server may never open the control socket. One readiness wait
// bounds that case under the operation guard, while individual status
// attempts can be retried without sending a mutation.
var managedServerReadyTimeout = 2 * time.Minute
var managedServerStatusAttempt = 10 * time.Second

// chatServiceSilent is the end of that wait itself, never the caller's
// cancellation or deadline. Only an explicit chat ensure adds a remedy.
type chatServiceSilent struct{}

func (chatServiceSilent) Error() string { return context.DeadlineExceeded.Error() }
func (chatServiceSilent) Unwrap() error { return context.DeadlineExceeded }

func waitManagedServer(caller context.Context, control managedchat.Control) (managedchat.Applied, error) {
	ctx, cancel := context.WithTimeout(caller, managedServerReadyTimeout)
	defer cancel()
	ended := func() error {
		if caller.Err() != nil {
			return caller.Err()
		}
		return chatServiceSilent{}
	}
	for {
		try, stop := context.WithTimeout(ctx, managedServerStatusAttempt)
		status, err := control.Call(try, "status")
		stop()
		if err == nil {
			return status, status.Validate()
		}
		if ctx.Err() != nil {
			return status, ended()
		}
		// A dial can report its deadline just before the context does.
		if !errors.Is(err, context.DeadlineExceeded) && !chatControlNotListening(err) {
			return status, err
		}
		select {
		case <-ctx.Done():
			return status, ended()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func chatControlNotListening(err error) bool {
	var dialErr *net.OpError
	return errors.As(err, &dialErr) && dialErr.Op == "dial" && dialErr.Net == "unix" &&
		(errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED))
}

type boundedChatWriter struct {
	Out       io.Writer
	Remaining int
}

func (w *boundedChatWriter) Write(p []byte) (int, error) {
	if len(p) > w.Remaining {
		return 0, errors.New("managed chat response exceeds its bound")
	}
	n, err := w.Out.Write(p)
	w.Remaining -= n
	return n, err
}

var managedChatNativeExec = runNativeBoxExec

func runManagedChatExec(ctx context.Context, cfg *agentbox.Config, argv []string, in *os.File, out, notice io.Writer) error {
	// The socket path is the box's name: a replacement would answer. Compare
	// with the run the operation started or read right before dialing.
	details, err := container.New(cfg.Space).CheckExpectedRun(ctx, cfg.Name, "the chat command "+argv[0])
	if expected, ok := ctx.Value(enrolledConnectRunKey{}).(chatConnectTarget); ok && expected.Box == cfg.Name {
		var stopped *container.StoppedDuringOperation
		if errors.As(err, &stopped) {
			return enrollmentTargetChanged(expected.Box)
		}
		if err := checkEnrolledConnectRun(expected, details, err); err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	if !spaceenv.Native() {
		return errors.New("managed chat requires the native controller")
	}
	return managedChatNativeExec(ctx, cfg.Name, argv, in, out, notice)
}

func runNativeBoxExec(ctx context.Context, box string, argv []string, in *os.File, out, notice io.Writer) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", sandbox.SocketHostPath(box))
	if err != nil {
		return err
	}
	if in == nil {
		in, err = os.Open(os.DevNull)
		if err != nil {
			_ = conn.Close()
			return err
		}
		defer func() { _ = in.Close() }()
	}
	return sshtransport.RunWithContextDeadline(ctx, conn, &ssh.ClientConfig{User: "sandbox", HostKeyCallback: ssh.InsecureIgnoreHostKey()}, remoteCommandString(argv), false, in, out, notice)
}

// newChatRuntimeClient keeps lifecycle output separate from the structured
// controller response. The worker's stdout is reserved for one Status value.
func newChatRuntimeClient(space string, notice io.Writer) *container.Client {
	return container.NewWithOutput(space, notice, notice)
}
