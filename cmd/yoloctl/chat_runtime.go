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

	"github.com/leogr/yoloctl/internal/account"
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
	var launch, explicitOpen, restart bool
	if len(req.Payload) > 0 {
		var err error
		switch req.Method {
		case "chat.ensure":
			var ensure chatEnsurePayload
			err = decodeBoundedJSON(bytes.NewReader(req.Payload), &ensure, 4096)
			input, explicitOpen, restart = ensure.chatRuntimeRequest, ensure.ExplicitOpen, ensure.Restart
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
	if roomErr == nil {
		if err := agentbox.CheckChatMigration(store, previousRoom); err != nil {
			return true, err
		}
	} else if !errors.Is(roomErr, os.ErrNotExist) {
		return true, roomErr
	} else if input.ArtifactMaxBytes != 0 {
		return true, fmt.Errorf("create the room first with yoloctl chat ensure --space %s", req.Space)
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
	if restart {
		return true, restartManagedChatService(ctx, req.Space, store, out, notice, publishRoles)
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
		input.backend, err = selectChatRoomBackend(ctx, req.Space, store, explicitOpen)
		if err != nil {
			return true, err
		}
	}
	intent, err := chatRuntimeIntent(ctx, req.Space, req.Method, input, store)
	if err != nil {
		return true, err
	}
	if req.Method == "chat.ensure" && input.backend == "" && ctx.Value(warmKey{}) != nil {
		if err := warmChatServer(ctx, req.Space, store, input, boxes, inventory); err != nil {
			return true, err
		}
	}
	if err := controller.BeginScopedEffects(ctx, addDesiredImageIntent(ctx, intent)); err != nil {
		return true, err
	}
	var enrollment chatConnectTarget
	var invitationWork preparedEnrollmentInvites
	var invitations *chatEnrollmentInvitations
	var enrolledRoom *managedchat.Room
	enrollmentFailure := func(cause error) error {
		if enrollRequest.Review == nil || enrolledRoom == nil {
			return cause
		}
		saved := chatEnrollmentReply{Status: managedchat.Status{Room: enrolledRoom}, Target: enrollment, Invitations: invitations}
		return errors.Join(cause, json.NewEncoder(out).Encode(saved))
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
		if input.backend.IsService() {
			if err := requireInstalledChatPair(ctx); err != nil {
				return true, err
			}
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
		if err := ensureManagedServer(ctx, req.Space, store, r, boxes, notice); err != nil {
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
			invitationWork, err = preflightEnrollmentInvites(ctx, store, r, enrollRequest, inventory, boxes)
			if err != nil {
				return true, err
			}
			invitations = invitationWork.result()
			enrollment, err = admitChatEnrollment(ctx, store, r, generation, input.Box, boxes, inventory, notice)
			if err != nil {
				return true, err
			}
			r, err = store.Enroll(managedchat.Box{Name: enrollment.Box, ID: enrollment.BoxID}, generation, inventory)
			if err != nil {
				return true, err
			}
			changed, _ := activeChatMember(r, enrollment.Box)
			enrollment.MemberID, enrolledRoom = changed.ID, r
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
		// Desired state is durable first. A failure leaves explicit pending
		// application; retained recovery tokens never imply live enforcement.
		proof, err := store.Render(r)
		if err != nil {
			publicationFailed = true
			return true, enrollmentFailure(chatPublicationPending(req.Space, err))
		}
		if err := applyManagedMembershipFn(ctx, store, r, proof, boxes); err != nil {
			publicationFailed = true
			return true, enrollmentFailure(chatPublicationPending(req.Space, err))
		}
		if err := store.ClearRevokedProjections(r); err != nil {
			publicationFailed = true
			return true, enrollmentFailure(chatPublicationPending(req.Space, err))
		}

	}
	boxes, err = newBoxStateResolver().ResolveSpace(ctx, req.Space, boxstate.RuntimeInventory)
	if err != nil {
		return true, enrollmentFailure(err)
	}
	if err := publishRoles(boxes, notice); err != nil {
		return true, enrollmentFailure(err)
	}
	if invitations != nil {
		current, err := store.Load()
		if err != nil {
			return true, enrollmentFailure(err)
		}
		enrolledRoom = current
		if err := invitationWork.apply(ctx, store, current, enrollment, invitations); err != nil {
			return true, enrollmentFailure(err)
		}
	}
	status, err := observeManagedChatFn(ctx, store, boxes)
	if err != nil {
		return true, enrollmentFailure(err)
	}
	if req.Method == "chat.ensure" {
		if err := store.RemoveLegacyRoleProjections(status.Room); err != nil {
			cliWarn(logging.Chat, "could not remove older role instructions: %v", err)
		}
	}
	if input.Connect || enrollRequest.Review != nil {
		return true, json.NewEncoder(out).Encode(chatEnrollmentReply{
			Status: status, Target: enrollment, StateChanged: !chatEnrollmentStateMatches(enrollment, boxes), Invitations: invitations,
		})
	}
	return true, json.NewEncoder(out).Encode(status)
}

// Resolve the same server/member names that the mutation will use while the
// native lock is held. Payload omissions and immutable IDs are not scopes.
func chatRuntimeIntent(ctx context.Context, space, method string, input chatRuntimeRequest, store managedchat.Store) (controller.EffectIntent, error) {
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
	case "chat.ensure":
		// A newly declared managed server is explicitly agentless; it never
		// selects the space's default account.
		if input.backend == "" {
			boxLifecycleFootprint(ctx, space, server, boxRequest{account: account.None}, &f)
		}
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
		r, err = store.EnsureBackendWithArtifactLimit(server, human, inventory, input.backend, input.newRoomArtifactMaxBytes)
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

func managedServerArgv() []string {
	// SQLite/WAL/artifact files must also be private for native backup. This
	// fixed, non-secret wrapper runs inside the ordinary confined session.
	return agentbox.ChatServerCommand()
}

func managedServerConfig(space string, server managedchat.Box) *agentbox.Config {
	return &agentbox.Config{Name: server.Name, ID: server.ID, Space: space,
		Agent: "none", Account: "none", Image: defaultAgentboxImage,
		Workdir: agentbox.NewEphemeralWorkdir(server.Name), Features: []string{"yolo.chat.skill"}, SessionCommand: managedServerArgv()}
}

func validateManagedServer(cfg *agentbox.Config, r *managedchat.Room) error {
	return agentbox.ValidateChatServer(cfg, r.Server)
}

// verifyChatServerBox finds the room's reserved server box and checks its
// declaration and, when a container exists, its inspected runtime. A missing
// box gives no box and no error; an unrelated or changed one is refused.
// running is the inspection's own answer, false when nothing was inspected.
func verifyChatServerBox(ctx context.Context, space string, r *managedchat.Room, boxes []boxstate.Box) (_ *boxstate.Box, _ *agentbox.Config, running bool, _ error) {
	var current *boxstate.Box
	for i := range boxes {
		if boxes[i].Name == r.Server.Name {
			current = &boxes[i]
			break
		}
	}
	var cfg *agentbox.Config
	if current != nil && current.Declaration == boxstate.DeclarationDeclared {
		cfg = current.Config
	}
	if cfg == nil && current != nil && current.Container != nil {
		return nil, nil, false, errors.New("managed chat cannot adopt an undeclared server container")
	}
	if cfg != nil {
		if err := validateManagedServer(cfg, r); err != nil {
			return nil, nil, false, err
		}
	}
	if cfg != nil && current.Container != nil {
		details, err := container.New(space).Inspect(ctx, cfg.Name)
		if err != nil {
			return nil, nil, false, err
		}
		if err := agentbox.VerifyChatRuntime(cfg, details); err != nil {
			return nil, nil, false, err
		}
		running = details.Running
	}
	return current, cfg, running, nil
}

func ensureManagedServer(ctx context.Context, space string, store managedchat.Store, r *managedchat.Room, boxes []boxstate.Box, notice io.Writer) error {
	if r.Backend.IsService() {
		return ensureManagedChatService(ctx, space, store, r, boxes)
	}
	// The server run this operation creates, starts or reads is the one its
	// execs, session start and reload assume (container.ExpectedRuns): the
	// record exists before any creation, so a created run is its own start.
	ctx = container.WithExpectedRuns(ctx)
	_, cfg, _, err := verifyChatServerBox(ctx, space, r, boxes)
	if err != nil {
		return err
	}
	proof, err := store.Render(r)
	if err != nil {
		return err
	}
	if cfg == nil {
		unlock, err := agentbox.LockConfig(space, r.Server.Name)
		if err != nil {
			return err
		}
		defer unlock()
		cfg = managedServerConfig(space, r.Server)
		if err := cfg.Save(); err != nil {
			return err
		}
	}
	c := newChatRuntimeClient(space, notice)
	prep, err := checkAgentboxRuntimePreparation(ctx, c, cfg, true)
	if err != nil {
		return refuseLegacyRun(ctx, c, space, cfg.Name, notice, err, legacyStart)
	}
	return applyManagedServerBoxFn(ctx, c, store, r, cfg, proof, prep, notice)
}

var applyManagedServerBoxFn = applyManagedServerBox

func applyManagedServerBox(ctx context.Context, c *container.Client, store managedchat.Store, r *managedchat.Room, cfg *agentbox.Config, proof managedchat.Rendered, prep runtimePreparation, notice io.Writer) error {
	space := cfg.Space
	var prepared nativePreparedStart
	defer func() { closeNativeStart(prepared) }()
	if err := finishAgentboxRuntimePreparation(ctx, c, cfg, prep, func(check context.Context, declared *agentbox.Config) (bool, error) {
		return qualifyNativeRuntimePreparation(check, c, declared, &prepared)
	}); err != nil {
		return refuseLegacyRun(ctx, c, space, cfg.Name, notice, err, legacyStart)
	}
	plan, policy, err := managedServerPlanFn(ctx, c, cfg)
	if err != nil {
		return err
	}
	if err := managedServerPlanError(plan, cfg.Name, space); err != nil {
		return err
	}
	if plan.NeedsCreate {
		if err := container.ExpectedRunsFrom(ctx).StartAllowed(cfg.Name, "creating it again"); err != nil {
			return err
		}
		if err := newManagedLiveApplier(c, notice).Create(ctx, cfg, policy); err != nil {
			return err
		}
	}
	details, err := c.Inspect(ctx, cfg.Name)
	if err != nil {
		return err
	}
	// A run this operation created or already expects is never started
	// again; a server box found stopped at its first read is started once.
	if details.Running {
		container.ExpectedRunsFrom(ctx).ExpectIfUnset(cfg.Name, container.RunOf(details))
	} else {
		if err := container.ExpectedRunsFrom(ctx).StartAllowed(cfg.Name, "starting it again"); err != nil {
			return err
		}
		if err := startExistingAgentboxContainerPrepared(ctx, c, cfg, prepared); err != nil {
			return err
		}
	}
	var capabilities bytes.Buffer
	if err := runManagedChatExec(ctx, cfg, []string{"/usr/local/bin/aircd", "features"}, nil, &boundedChatWriter{Out: &capabilities, Remaining: managedchat.ControlLimit}, notice); err != nil {
		return fmt.Errorf("managed server image lacks required AIRC interfaces: %w", err)
	}
	var features managedchat.Features
	if err := json.Unmarshal(capabilities.Bytes(), &features); err != nil {
		return errors.New("invalid AIRC managed feature probe")
	}
	if err := features.Require("unix-listeners", "unix-artifacts", "control-reload", "multiline", "server-presence"); err != nil {
		return err
	}
	if r.Schema == managedchat.LiveAccessRoomSchema || features.Has("invite-access") {
		if err := features.Require("invite-access", "control-invite-access", managedchat.UploadIDFeature); err != nil {
			return err
		}
		var clientFeatures bytes.Buffer
		if err := runManagedChatExec(ctx, cfg, []string{"/usr/local/bin/airc", "features"}, nil,
			&boundedChatWriter{Out: &clientFeatures, Remaining: managedchat.ControlLimit}, notice); err != nil {
			return err
		}
		var client managedchat.Features
		if err := json.Unmarshal(clientFeatures.Bytes(), &client); err != nil {
			return errors.New("invalid AIRC managed client feature probe")
		}
		if err := client.Require("client-invites", managedchat.UploadIDFeature); err != nil {
			return agentbox.StartRecreateError(cfg, err.Error())
		}
	} else if err := features.Require("acl-revoke"); err != nil {
		return err
	}
	if r.Schema >= 2 {
		if err := features.Require("channel-add-reload"); err != nil {
			return err
		}
	}
	if err := runManagedChatExec(ctx, cfg, []string{"/usr/local/bin/aircd", "check", "--config", managedchat.ServerConfigMount + "/server.toml"}, nil, io.Discard, notice); err != nil {
		return err
	}
	updated := false
	if _, err := ensureAgentSession(ctx, c, space, cfg.Name, notice, true, &updated, sessionStartOptions{chatEnsureOwnsApply: true}); err != nil {
		return err
	}
	control, _, err := managedServerControl(ctx, r, cfg)
	if err != nil {
		return err
	}
	return ensureBoxChatApplication(ctx, store, r, control, proof, func(operation string) error {
		_, err := c.CheckExpectedRun(ctx, cfg.Name, operation)
		return err
	})
}

// ensureBoxChatApplication is the application tail of explicit ensure after
// the workload starts or its holder is reused. Matching status seeds history
// without asking for another reload.
func ensureBoxChatApplication(ctx context.Context, store managedchat.Store, r *managedchat.Room, control managedchat.Control, proof managedchat.Rendered, checkRun func(string) error) error {
	status, err := waitManagedServer(ctx, control)
	if err != nil {
		return err
	}
	if r.ChannelLifecyclePending {
		if err := checkRun("the chat lifecycle reconciliation"); err != nil {
			return err
		}
		return reconcileChatChannelLifecycle(ctx, store, r, control, status, proof, true)
	}
	if err := status.Matches(proof); err == nil {
		return recordAppliedChoiceOperators(ctx, control, store, r, proof, nil)
	}
	if err := checkRun("the chat server reload"); err != nil {
		return err
	}
	if _, err := control.Call(ctx, "reload"); err != nil {
		return err
	}
	status, err = control.Call(ctx, "status")
	if err != nil {
		return err
	}
	return recordAppliedChoiceOperators(ctx, control, store, r, proof, status.Matches(proof))
}

// managedServerPlanFn is managedServerPlan, a seam for the pre-warm check.
var managedServerPlanFn = managedServerPlan

// managedServerPlan is the server box's reconcile plan: inspect plus Diff
// against its declaration, with the image name resolved without building.
func managedServerPlan(ctx context.Context, c *container.Client, cfg *agentbox.Config) (agentbox.DiffPlan, []byte, error) {
	actual, err := (agentbox.LiveInspector{Client: c}).Inspect(ctx, cfg)
	if err != nil {
		return agentbox.DiffPlan{}, nil, err
	}
	policy, err := agentbox.ComposePolicyForContainer(cfg, actual)
	if err != nil {
		return agentbox.DiffPlan{}, nil, err
	}
	image, _, err := agentbox.ResolvedImage(cfg)
	if err != nil {
		return agentbox.DiffPlan{}, nil, err
	}
	return agentbox.Diff(cfg, actual, image, policy), policy, nil
}

// managedServerPlanError refuses drift of an existing server, including its
// temporary-directory deployment drift: ensure never restarts or recreates it
// and never reports it repaired. The refusal names the exact commands for
// the server box, as the stale-image refusal does for other boxes.
func managedServerPlanError(plan agentbox.DiffPlan, name, space string) error {
	if !plan.NeedsRecreate && !plan.NeedsRestart {
		return nil
	}
	if plan.NeedsRecreate {
		if err := damagedProgramSetFn(space); err != nil {
			return err
		}
	}
	reason := plan.RecreateReason
	if reason == "" {
		reason = plan.RestartReason
	}
	return fmt.Errorf("the managed chat server box %q runtime changed (%s); the server was not recreated. Inspect with yoloctl box diff %s --space %s, then explicitly use yoloctl box recreate %s --space %s", name, reason, name, space, name, space)
}

func managedServerControl(ctx context.Context, r *managedchat.Room, cfg *agentbox.Config) (managedchat.Control, *container.Details, error) {
	if r.Backend.IsService() {
		return managedchat.Control{}, nil, errors.New("this chat operation requires a box-backed server")
	}
	var control managedchat.Control
	if err := validateManagedServer(cfg, r); err != nil {
		return control, nil, err
	}
	details, err := container.New(cfg.Space).Inspect(ctx, cfg.Name)
	if err != nil {
		return control, nil, err
	}
	if !details.Running {
		return control, details, errors.New("managed server container is stopped")
	}
	if err := agentbox.VerifyChatRuntime(cfg, details); err != nil {
		return control, details, err
	}
	dir, _ := layout.ChatControlDir(r.ID)
	native := spaceenv.Current()
	control = managedchat.Control{Socket: dir + "/control.sock", VerifyPeer: func(conn *net.UnixConn) error { return verifyChatControlPeer(conn, details.ID, native.UID, native.GID) }}
	return control, details, nil
}

// applyManagedMembershipFn and observeManagedChatFn are the managed server's
// membership application and the status read after a chat mutation; tests
// substitute the server.
var (
	applyManagedMembershipFn = applyManagedMembership
	observeManagedChatFn     = observeManagedChat
)

func applyManagedMembership(ctx context.Context, store managedchat.Store, r *managedchat.Room, want managedchat.Rendered, boxes []boxstate.Box) error {
	if r.Backend.IsService() {
		return reloadChatService(ctx, spaceenv.Current().Space, store, r, want)
	}
	for _, box := range boxes {
		if box.Name == r.Server.Name {
			control, _, err := managedServerControl(ctx, r, box.Config)
			if err != nil {
				return err
			}
			if r.ChannelLifecyclePending {
				before, err := control.Call(ctx, "status")
				if err != nil {
					return err
				}
				return reconcileChatChannelLifecycle(ctx, store, r, control, before, want, false)
			}
			if _, err := control.Call(ctx, "reload"); err != nil {
				return err
			}
			status, err := control.Call(ctx, "status")
			if err != nil {
				return err
			}
			return recordAppliedChoiceOperators(ctx, control, store, r, want, status.Matches(want))
		}
	}
	return errors.New("managed server is absent; run chat ensure to apply the pending generation")
}

// A dead server may never open the control socket. One readiness wait
// bounds that case under the operation guard, while individual status
// attempts can be retried without sending a mutation.
var managedServerReadyTimeout = 2 * time.Minute
var managedServerStatusAttempt = 10 * time.Second

func waitManagedServer(ctx context.Context, control managedchat.Control) (managedchat.Applied, error) {
	ctx, cancel := context.WithTimeout(ctx, managedServerReadyTimeout)
	defer cancel()
	for {
		try, stop := context.WithTimeout(ctx, managedServerStatusAttempt)
		status, err := control.Call(try, "status")
		expired := errors.Is(err, context.DeadlineExceeded) && try.Err() == context.DeadlineExceeded
		stop()
		if err == nil {
			return status, status.Validate()
		}
		if ctx.Err() != nil {
			return status, ctx.Err()
		}
		if !expired && !chatControlNotListening(err) {
			return status, err
		}
		select {
		case <-ctx.Done():
			return status, ctx.Err()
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

// Resolve the server's image before the room/publication gate. This does not
// reserve a room identity, write a token, save a box or adopt a container.
func warmChatServer(ctx context.Context, space string, store managedchat.Store, input chatRuntimeRequest, boxes []boxstate.Box, inventory managedchat.Inventory) error {
	if err := inventory.Validate(); err != nil {
		return err
	}
	room, err := store.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	server, human := input.ServerBox, input.Human
	if room != nil {
		if server == "" {
			server = room.Server.Name
		}
		if human == "" {
			human = room.Human.Name
		}
		if server != room.Server.Name || human != room.Human.Name {
			return errors.New("managed chat already has a different room owner configuration")
		}
	} else {
		if server == "" {
			server = managedchat.DefaultBox
		}
		if human == "" {
			human = input.DefaultHuman
		}
		if human == "" {
			return errors.New("first room creation needs --human NAME")
		}
		if _, exists := inventory.Declarations[server]; exists || inventory.Runtime[server] {
			return errors.New("managed chat server name conflicts with an existing box")
		}
	}
	for _, box := range boxes {
		if box.Name == server && box.Config != nil {
			if room != nil {
				if err := validateManagedServer(box.Config, room); err != nil {
					return err
				}
			}
			c := container.New(space)
			if room != nil && room.RuntimeEnabled && !room.Prepared && !inventory.Runtime[server] {
				// Import restores the private leaves before ensure publishes
				// Prepared. With no server container, defer projection and
				// drift checks until ensureManagedServer runs after that save.
				if err := store.Verify(room); err != nil {
					return err
				}
				state, _ := ctx.Value(warmKey{}).(*imageWarmState)
				if state == nil || !state.enabled {
					return nil
				}
				state.box = box.Config.Name
				return state.warmBoxImageBeforeEffects(defaultCreationContext(ctx, box.Config), c, box.Config, true)
			}
			// The server's own refusal (recreate or restart drift), before
			// any image work: ensure never repairs an existing server.
			if plan, _, err := managedServerPlanFn(ctx, c, box.Config); err != nil {
				return err
			} else if err := managedServerPlanError(plan, box.Config.Name, space); err != nil {
				return err
			}
			return warmBoxBeforeEffects(defaultCreationContext(ctx, box.Config), c, box.Config, true)
		}
	}
	if room != nil {
		cfg := managedServerConfig(space, room.Server)
		return warmBoxBeforeEffects(defaultCreationContext(ctx, cfg), container.New(space), cfg, false)
	}
	// The native lock and inventory check above qualify the proposed server.
	// Its ID is issued at apply and does not participate in image identity.
	reservation := managedchat.Box{Name: server}
	cfg := managedServerConfig(space, reservation)
	return warmBoxBeforeEffectsWithFeatures(defaultCreationContext(ctx, cfg), container.New(space), cfg, false,
		func(c *agentbox.Config) ([]string, error) { return agentbox.PlannedChatServerFeatures(c, reservation) })
}
