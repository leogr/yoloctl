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
	"slices"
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
	Recreate         bool   `json:"recreate,omitempty"`
	Nickname         string `json:"nickname,omitempty"`
	ArtifactMaxBytes int    `json:"artifact_max_bytes,omitempty"`

	backend                 managedchat.ServerBackend // selected by the worker under its native space lock
	newRoomArtifactMaxBytes int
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

func runControllerChatRuntime(ctx context.Context, req controller.Request, out, notice io.Writer) (_ bool, result error) {
	if req.Method != "chat.ensure" && req.Method != "chat.status" && req.Method != "chat.enroll" && req.Method != "chat.revoke" && req.Method != "chat.nickname" && req.Method != "chat.attach-target" {
		return false, nil
	}
	if len(req.Args) != 0 || len(req.Flags) != 0 || req.Terminal || req.View || req.Session != nil {
		return true, errors.New("managed chat runtime accepts only a typed payload")
	}
	var input chatRuntimeRequest
	var launch, explicitOpen, restart bool
	var explicitConnect bool
	if len(req.Payload) > 0 {
		var err error
		switch req.Method {
		case "chat.enroll":
			var enrollment chatEnrollmentRequest
			err = decodeBoundedJSON(bytes.NewReader(req.Payload), &enrollment, 4096)
			input, explicitConnect = enrollment.chatRuntimeRequest, enrollment.ExplicitConnect
		case "chat.ensure":
			var ensure chatEnsurePayload
			err = decodeBoundedJSON(bytes.NewReader(req.Payload), &ensure, 4096)
			input, explicitOpen, restart = ensure.chatRuntimeRequest, ensure.ExplicitOpen, ensure.Restart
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
	if req.Method == "chat.nickname" && (input.ServerBox != "" || input.Human != "" || input.DefaultHuman != "" || input.Box != "" || input.MemberID != "" || input.Recreate || input.Nickname == "") {
		return true, errors.New("chat nickname accepts only nickname and desired generation")
	}
	if input.Recreate && (req.Method == "chat.enroll" || req.Method == "chat.revoke") {
		ctx = container.WithExpectedRuns(ctx)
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
	release, err := spacelock.Acquire(ctx, req.Space, true)
	if err != nil {
		return true, err
	}
	// Session preflight and ensure use the same operator guard as box start.
	held := true
	defer func() {
		held = false
		release()
	}()
	ctx = context.WithValue(ctx, spaceHeldKey{}, func() bool { return held })
	if room, err := store.Load(); err == nil {
		if err := agentbox.CheckChatMigration(store, room); err != nil {
			return true, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return true, err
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
	var allocatedAgent *agentbox.Config
	var allocation *chatEnrollmentSessionTarget
	var allocationErr error
	// revokedAgent is a revoked member's agent box that --recreate created or
	// replaced: it gets the ordinary detached session after publication, with
	// no enrollment target or connection.
	var revokedAgent *agentbox.Config
	var revokedMember string
	if req.Method == "chat.ensure" {
		if input.Box != "" || input.MemberID != "" || input.Recreate || input.Generation != 0 {
			return true, errors.New("invalid chat ensure fields")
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
	if input.Recreate && (req.Method == "chat.enroll" || req.Method == "chat.revoke") && ctx.Value(warmKey{}) != nil {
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
		if input.ServerBox != "" || input.Human != "" || input.DefaultHuman != "" {
			return true, errors.New("membership operation cannot replace room ownership")
		}
		var cfg *agentbox.Config
		if req.Method == "chat.enroll" {
			if input.Box == "" || input.MemberID != "" {
				return true, errors.New("chat enroll needs one box")
			}
			cfg, err = resolveChatEnrollment(req.Space, input.Box, r, generation, inventory)
		} else {
			if input.MemberID == "" || input.Box != "" {
				return true, errors.New("chat revoke requires one box name or member ID")
			}
			var member managedchat.Member
			member, err = r.RevokeTarget(input.MemberID)
			if err == nil {
				cfg, err = agentbox.Load(req.Space, member.Name)
			}
		}
		if err != nil {
			return true, err
		}
		if err := warmBoxBeforeEffects(defaultCreationContext(ctx, cfg), container.New(req.Space), cfg, true); err != nil {
			return true, err
		}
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
			input.newRoomArtifactMaxBytes, err = newChatArtifactLimit(ctx, req.Space, store, input.backend)
			if err != nil {
				return true, err
			}
		}
		if _, err := ensureManagedRoom(store, input, inventory); err != nil {
			return true, err
		}
		if err := publishRoles(boxes, io.Discard); err != nil {
			return true, err
		}
		r, err := store.Load()
		if err != nil {
			return true, err
		}
		if err := ensureManagedServer(ctx, req.Space, store, r, boxes, notice); err != nil {
			return true, err
		}
		if err := store.ClearRevokedProjections(r); err != nil {
			return true, fmt.Errorf("chat applied; revoked projection cleanup pending: %w", err)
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
		var changed managedchat.Member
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
			cfg, err := prepareChatEnrollmentWith(req.Space, input.Box, r, generation, inventory, func(cfg *agentbox.Config) error {
				if !input.Recreate || !cfg.HasAgent() || hasActiveEnrollment(r, cfg) {
					return nil
				}
				var err error
				ctx, err = prepareSessionLaunch(ctx, req.Space, cfg.Name, true)
				return err
			})
			if err != nil {
				return true, err
			}
			inventory.Declarations[cfg.Name] = cfg.ID
			if input.Recreate && !hasActiveEnrollment(r, cfg) {
				if err := store.Verify(r); err != nil {
					return true, err
				}
				if err := stopChatEnrollmentRun(ctx, req.Space, cfg, boxes, notice); err != nil {
					return true, err
				}
			}
			r, err = store.Enroll(managedchat.Box{Name: cfg.Name, ID: cfg.ID}, generation, inventory)
			if err != nil {
				return true, err
			}
			for _, m := range r.Members {
				if !m.Revoked && m.BoxID == cfg.ID && m.Name == cfg.Name {
					changed = m
				}
			}
			if input.Recreate && cfg.HasAgent() {
				allocatedAgent = cfg
			}
		default:
			if input.MemberID == "" || input.Box != "" {
				return true, errors.New("chat revoke requires one box name or member ID")
			}
			// The native space lock is held, so this names the member Revoke
			// resolves again inside its mutation.
			changed, err = r.RevokeTarget(input.MemberID)
			if err != nil {
				return true, err
			}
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
			if req.Method == "chat.revoke" {
				return true, fmt.Errorf("desired revoke for member %s saved; runtime application pending: %w", changed.ID, err)
			}
			return true, err
		}
		if err := applyManagedMembershipFn(ctx, store, r, proof, boxes); err != nil {
			publicationFailed = true
			return true, fmt.Errorf("desired membership saved; runtime application pending: %w", err)
		}
		if err := store.ClearRevokedProjections(r); err != nil {
			publicationFailed = true
			return true, fmt.Errorf("chat applied; revoked projection cleanup pending: %w", err)
		}
		if input.Recreate {
			var prepareAllocation func(*agentbox.Config) error
			var revoking *agentbox.Config
			switch {
			case allocatedAgent != nil:
				prepareAllocation = func(*agentbox.Config) error {
					var err error
					ctx, err = prepareSessionLaunch(ctx, req.Space, allocatedAgent.Name, true)
					return err
				}
			case req.Method == "chat.revoke":
				// The locked, ID-checked declaration decides; the operation's
				// run record stays in ctx for the later session start.
				prepareAllocation = func(cfg *agentbox.Config) error {
					if !cfg.HasAgent() {
						return nil
					}
					var err error
					ctx, err = prepareSessionLaunch(ctx, req.Space, cfg.Name, true)
					revoking = cfg
					return err
				}
			}
			recreated, err := recreateChatMember(ctx, req.Space, changed, notice, prepareAllocation)
			if err != nil {
				return true, err
			}
			if revoking != nil && (recreated.ContainerCreated || recreated.ContainerRecreated) {
				revokedAgent, revokedMember = revoking, changed.ID
			}
			if allocatedAgent != nil && (recreated.ContainerCreated || recreated.ContainerRecreated) {
				if run, ok := container.ExpectedRunsFrom(ctx).Started(changed.Name); ok && validEnrollmentRun(run) {
					allocation = &chatEnrollmentSessionTarget{
						Space: req.Space, DiskID: r.DiskID, RoomID: r.ID, MemberID: changed.ID, BoxID: changed.BoxID, Box: changed.Name, Run: run,
					}
				}
				if allocation == nil {
					allocationErr = fmt.Errorf("box %s is enrolled. %w", changed.Name, &container.RunUnknown{Box: changed.Name, Next: "the enrollment session start"})
				}
			}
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
	}
	if allocation != nil && explicitConnect {
		return true, json.NewEncoder(out).Encode(chatEnrollmentResponse{Status: status, SessionTarget: allocation})
	}
	if err := json.NewEncoder(out).Encode(status); err != nil {
		return true, err
	}
	if allocationErr != nil {
		return true, allocationErr
	}
	if allocation != nil {
		ctx = withEnrollmentRun(ctx, *allocation)
		connectStartedChatParticipantFn(ctx, allocatedAgent, notice)
		if err := startDetachedAgent(ctx, allocatedAgent, notice, true, false, false); err != nil {
			return true, fmt.Errorf("box %s is enrolled. %w", allocatedAgent.Name, err)
		}
	}
	if revokedAgent != nil {
		return true, startRevokedAgentSession(ctx, revokedAgent, revokedMember, notice)
	}
	return true, nil
}

// startRevokedAgentSession gives a revoked member's created or replaced agent
// box its ordinary detached session: no enrollment target or chat connection.
// A failure keeps the confirmed revocation in front of its cause.
func startRevokedAgentSession(ctx context.Context, cfg *agentbox.Config, memberID string, notice io.Writer) error {
	if err := startDetachedAgent(ctx, cfg, notice, true, false, false); err != nil {
		return &revokedSessionError{memberID: memberID, box: cfg.Name, cause: err}
	}
	return nil
}

type revokedSessionError struct {
	memberID, box string
	cause         error
}

func (e *revokedSessionError) Error() string {
	return "Chat membership " + e.memberID + " for box " + e.box + " is revoked. " + e.cause.Error()
}

func (e *revokedSessionError) Unwrap() error { return e.cause }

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
		if input.Recreate {
			boxLifecycleFootprint(ctx, space, input.Box, boxRequest{}, &f)
		}
	case "chat.revoke":
		if current == nil {
			return globalIntent, nil
		}
		member, err := current.RevokeTarget(input.MemberID)
		if err != nil {
			return controller.EffectIntent{}, err
		}
		f.write(boxResource(member.Name))
		if input.Recreate {
			boxLifecycleFootprint(ctx, space, member.Name, boxRequest{}, &f)
		}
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
		cfg = &agentbox.Config{Name: r.Server.Name, ID: r.Server.ID, Space: space, Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(r.Server.Name), Features: []string{"yolo.chat.skill"}, SessionCommand: managedServerArgv()}
		if err := cfg.Save(); err != nil {
			return err
		}
	}
	c := newChatRuntimeClient(space, notice)
	var prepared nativePreparedStart
	defer func() { closeNativeStart(prepared) }()
	if err := preflightAgentboxRuntimeQualified(ctx, c, cfg, true, func(check context.Context, declared *agentbox.Config) (bool, error) {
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
	if err := features.Require("unix-listeners", "unix-artifacts", "control-reload", "acl-revoke", "multiline", "server-presence"); err != nil {
		return err
	}
	if r.Schema == 2 {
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
		return recordAppliedChoiceOperators(store, r, proof, nil)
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
	return recordAppliedChoiceOperators(store, r, proof, status.Matches(proof))
}

func prepareChatEnrollment(space, name string, r *managedchat.Room, generation uint64, inventory managedchat.Inventory) (*agentbox.Config, error) {
	return prepareChatEnrollmentWith(space, name, r, generation, inventory, nil)
}

func prepareChatEnrollmentWith(space, name string, r *managedchat.Room, generation uint64, inventory managedchat.Inventory, prepare func(*agentbox.Config) error) (*agentbox.Config, error) {
	unlock, err := agentbox.LockConfig(space, name)
	if err != nil {
		return nil, err
	}
	defer unlock()
	cfg, err := resolveChatEnrollment(space, name, r, generation, inventory)
	if err != nil {
		return nil, err
	}
	if prepare != nil {
		if err := prepare(cfg); err != nil {
			return nil, err
		}
	}
	if err := cfg.Save(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func resolveChatEnrollment(space, name string, r *managedchat.Room, generation uint64, inventory managedchat.Inventory) (*agentbox.Config, error) {
	if generation != r.Generation || name == r.Server.Name || name == r.Human.Name {
		return nil, errors.New("chat enrollment generation or identity precondition changed")
	}
	id, ok := inventory.Declarations[name]
	if !ok {
		return nil, errors.New("chat enrollment needs an existing declaration")
	}
	for _, m := range r.Members {
		if !m.Revoked && m.Name == name && m.BoxID != id {
			return nil, fmt.Errorf("box %s's previous membership (member %s) is still active; if it is stale, run yoloctl chat revoke %s --space %s, then enroll again", name, m.ID, m.ID, space)
		}
	}
	cfg, err := agentbox.Load(space, name)
	if err != nil {
		return nil, err
	}
	if cfg.ID != id {
		return nil, errors.New("enrollment declaration changed after inventory")
	}
	if cfg.ID == "" {
		cfg.ID = agentbox.NewIdentity()
	}
	if !slices.Contains(cfg.Features, "yolo.chat.skill") {
		cfg.Features = append(cfg.Features, "yolo.chat.skill")
	}
	if err := agentbox.ValidateDataMountDeclaration(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func hasActiveEnrollment(r *managedchat.Room, cfg *agentbox.Config) bool {
	member, ok := activeChatMember(r, cfg.Name)
	return ok && member.BoxID == cfg.ID
}

func stopChatEnrollmentRun(ctx context.Context, space string, cfg *agentbox.Config, boxes []boxstate.Box, notice io.Writer) error {
	for _, box := range boxes {
		if box.Name != cfg.Name || box.Runtime != boxstate.RuntimeRunning {
			continue
		}
		client := newChatRuntimeClient(space, notice)
		details, err := client.Inspect(ctx, cfg.Name)
		if err != nil {
			return err
		}
		// Inventory may carry nerdctl's display ID. Keep the inspected full
		// identity for the stop and its expected run.
		if details == nil || !details.Running || box.Container == nil || container.ValidateContainerID(details.ID) != nil ||
			(box.Container.ID != details.ID && box.Container.ID != shortID(details.ID)) {
			return errors.New("box runtime changed before chat enrollment; check box status before retrying")
		}
		if err := guardPrivilegedLaunch(ctx, cfg, launchRecreate, details, nil); err != nil {
			return err
		}
		stop := container.WithRequiredStopRun(ctx, cfg.Name, container.RunOf(details), "enrollment teardown. Check box status before retrying")
		lock, err := lockSessionBoxFn(space, cfg.Name)
		if err != nil {
			return err
		}
		defer lock.Release()
		return stopAgentboxRuntime(stop, client, space, cfg.Name, notice)
	}
	return nil
}

// recreateChatMember runs under the caller's native space lock and takes the
// member's box lock, so a replacement settles its conversation record.
//
// prepareAllocation, when set, runs before teardown with the locked
// declaration whose ID matched the member.
func recreateChatMember(ctx context.Context, space string, m managedchat.Member, notice io.Writer, prepareAllocation func(*agentbox.Config) error) (agentbox.ReconcileResult, error) {
	if m.ID == "" {
		return agentbox.ReconcileResult{}, errors.New("missing immutable member for recreation")
	}
	lock, err := lockSessionBoxFn(space, m.Name)
	if err != nil {
		return agentbox.ReconcileResult{}, err
	}
	defer lock.Release()
	cfg, err := agentbox.Load(space, m.Name)
	if errors.Is(err, os.ErrNotExist) {
		return agentbox.ReconcileResult{}, nil
	}
	if err != nil {
		return agentbox.ReconcileResult{}, err
	}
	if cfg.ID != m.BoxID {
		return agentbox.ReconcileResult{}, errors.New("member box name was reused; refusing to recreate its replacement")
	}
	ctx = container.WithExpectedRuns(ctx)
	var prepare func() error
	if prepareAllocation != nil {
		prepare = func() error { return prepareAllocation(cfg) }
	}
	return reconcileManagedWithAllocation(agentbox.WithChatRecreate(ctx), lock, newChatRuntimeClient(space, notice), cfg, notice, prepare)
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
			return recordAppliedChoiceOperators(store, r, want, status.Matches(want))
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

func runManagedChatExec(ctx context.Context, cfg *agentbox.Config, argv []string, in *os.File, out, notice io.Writer) error {
	// The socket path is the box's name: a replacement would answer. Compare
	// with the run the operation started or read right before dialing.
	c := container.New(cfg.Space)
	next := "the chat command " + argv[0]
	if target, ok := ctx.Value(enrollmentSessionKey{}).(chatEnrollmentSessionTarget); ok && target.Box == cfg.Name {
		_, err := inspectSessionRun(ctx, c, cfg.Name, next)
		var stopped *container.StoppedDuringOperation
		if errors.As(err, &stopped) {
			return enrollmentTargetChanged(cfg.Name)
		}
		if err != nil {
			return err
		}
	} else if _, err := c.CheckExpectedRun(ctx, cfg.Name, next); err != nil {
		return err
	}
	if !spaceenv.Native() {
		return errors.New("managed chat requires the native controller")
	}
	return runNativeBoxExec(ctx, cfg.Name, argv, in, out, notice)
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
	cfg := &agentbox.Config{Name: server, Space: space, Agent: "none", Account: "none", Image: defaultAgentboxImage, Workdir: agentbox.NewEphemeralWorkdir(server), Features: []string{"yolo.chat.skill"}, SessionCommand: managedServerArgv()}
	if room != nil {
		cfg.ID = room.Server.ID
	}
	return warmBoxBeforeEffects(defaultCreationContext(ctx, cfg), container.New(space), cfg, false)
}
