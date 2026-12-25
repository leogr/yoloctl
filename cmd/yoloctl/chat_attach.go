package main

import (
	"context"
	"errors"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/agentsession"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/container"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/spf13/cobra"
)

func resolveChatAttachTarget(r *managedchat.Room, boxes []boxstate.Box, memberID string) (managedchat.AttachTarget, error) {
	result := managedchat.AttachTarget{RoomID: r.ID, MemberID: memberID, State: "missing"}
	if _, err := chatInventory(boxes); err != nil {
		return result, err
	}
	if memberID == r.Human.ID {
		return result, errors.New("the human participant has no box session to attach")
	}
	for _, m := range r.Members {
		if m.ID != memberID {
			continue
		}
		result.BoxID = m.BoxID
		if m.Revoked {
			result.State = "revoked"
			return result, nil
		}
		if err := unreadableBox(boxes, m.Name); err != nil {
			return result, err
		}
		for _, box := range boxes {
			if box.Name != m.Name || box.Config == nil || box.Config.ID != m.BoxID {
				continue
			}
			result.Box = box.Name
			switch box.Runtime {
			case boxstate.RuntimeRunning:
				result.State = "running"
			case boxstate.RuntimeStopped:
				result.State = "stopped"
			}
			return result, nil
		}
		return result, nil
	}
	return result, errors.New("chat member is not present in the current room identity map")
}

var chatAttachIdentityFlags = []string{"chat-room-id", "chat-member-id", "chat-box-id"}

const recipeDeclarationFlag = "recipe-declaration-id"

func addChatAttachFlags(cmd *cobra.Command) {
	for _, name := range chatAttachIdentityFlags {
		cmd.Flags().String(name, "", "Expected managed chat identity for a typed participant attachment")
		_ = cmd.Flags().MarkHidden(name)
	}
	cmd.Flags().Bool("chat-allow-start", false, "The human confirmed starting a stopped matching participant")
	_ = cmd.Flags().MarkHidden("chat-allow-start")
	cmd.Flags().Uint64("chat-generation", 0, "Expected launch generation of an exact running participant session")
	cmd.Flags().String("chat-holder", "", "Expected holder identity of an exact running participant session")
	_ = cmd.Flags().MarkHidden("chat-generation")
	_ = cmd.Flags().MarkHidden("chat-holder")
	cmd.Flags().String("chat-disk-id", "", "Expected space disk of an exact running session of a box outside the chat")
	cmd.Flags().String("chat-declaration-id", "", "Expected declaration identity of that box, when it has one")
	_ = cmd.Flags().MarkHidden("chat-disk-id")
	_ = cmd.Flags().MarkHidden("chat-declaration-id")
	cmd.Flags().String(recipeDeclarationFlag, "", "Expected Pi declaration for an existing-holder recipe attachment")
	_ = cmd.Flags().MarkHidden(recipeDeclarationFlag)
}

// chatAttachSessionFlags name a box outside the chat by its exact session.
var chatAttachSessionFlags = []string{"chat-disk-id", "chat-declaration-id"}

// errChatSessionChanged refuses an exact attachment whose session is no
// longer the one the person saw.
var errChatSessionChanged error = sessionChangedError{}

// sessionChangedError is shown to the person as the sentence it is.
type sessionChangedError struct{}

func (sessionChangedError) Error() string { return "This session changed. Select its current wait." }

// errExactSessionChanged refuses an exact attachment that names no chat
// identity (a recipe run's) whose session is no longer the launch it read.
var errExactSessionChanged error = exactSessionChangedError{}

// exactSessionChangedError is that refusal in plain words; the worker marks
// its outcome record with ExactSessionRefusalKey so a caller tells it apart
// by that field, never by the sentence.
type exactSessionChangedError struct{}

func (exactSessionChangedError) Error() string {
	return "the box's session is not the running launch this command read; nothing was attached"
}

// ExactSessionRefusalKey marks the worker's outcome record of a refused
// exact attachment (value "session_changed").
const ExactSessionRefusalKey = "exact_session_refusal"

// chatAttachExpected is the exact running session a chat attachment names,
// or "" for an ordinary participant attachment.
func chatAttachExpected(cmd *cobra.Command) (uint64, string) {
	if cmd.Flags().Lookup("chat-holder") == nil {
		return 0, ""
	}
	generation, _ := cmd.Flags().GetUint64("chat-generation")
	holder, _ := cmd.Flags().GetString("chat-holder")
	return generation, holder
}

// chatAttachNamesRoom reports a chat attachment: any chat identity given.
func chatAttachNamesRoom(cmd *cobra.Command) bool {
	for _, name := range chatAttachIdentityFlags {
		if f := cmd.Flags().Lookup(name); f != nil && f.Changed {
			return true
		}
	}
	return false
}

func chatAttachGuardPresent(cmd *cobra.Command) bool {
	if cmd.Flags().Changed(recipeDeclarationFlag) {
		return true
	}
	for _, name := range append(append([]string{"chat-allow-start", "chat-generation", "chat-holder"}, chatAttachIdentityFlags...), chatAttachSessionFlags...) {
		if cmd.Flags().Changed(name) {
			return true
		}
	}
	return false
}

// validateChatAttachCommand runs under the native mutation lock, including the
// existing-holder path. A read-only lookup followed by name-only attach would
// let revocation or deletion/name reuse race the user's click.
func validateChatAttachCommand(cmd *cobra.Command, space string, args []string) error {
	if len(args) != 1 {
		return errors.New("managed chat attachment requires exactly one box")
	}
	given := 0
	for _, flag := range chatAttachIdentityFlags {
		if cmd.Flags().Changed(flag) {
			given++
		}
	}
	disk, declaration, outside, err := chatAttachOutside(cmd)
	if err != nil {
		return err
	}
	if cmd.Flags().Changed(recipeDeclarationFlag) {
		if given != 0 || outside {
			return errors.New("an existing-holder recipe attachment cannot include chat identities")
		}
		return validateRecipeExistingAttach(cmd, space, args[0])
	}
	if given == 0 {
		// No chat identity: only the exact running session a caller read
		// (generation and holder together, never start consent). The room
		// checks do not apply; the lock, the operator re-check, the effect
		// checkpoint and the holder's own check still do. A chat row for a
		// box outside the chat also names the space's disk and the box's
		// declaration ID when it has one.
		allowStart, _ := cmd.Flags().GetBool("chat-allow-start")
		generation, holder := chatAttachExpected(cmd)
		if generation == 0 || holder == "" || allowStart {
			return errors.New("managed chat attachment requires room, member and box identities")
		}
		b, err := resolveChatSessionBox(cmd.Context(), space, args[0])
		if err != nil {
			return err
		}
		if outside {
			if err := validateChatAttachOutside(b, disk, declaration); err != nil {
				return err
			}
			return validateChatAttachSession([]boxstate.Box{b}, args[0], generation, holder)
		}
		allowedNote := ""
		if boxUse, _ := cmd.Flags().GetBool("box-use"); boxUse {
			allowedNote = recipeLaunchNote(controllerBoxView{State: b, Config: b.Config})
		}
		actualGeneration, actualHolder := provenLaunchWithNote(b, allowedNote)
		if b.Name != args[0] || actualGeneration != generation || actualHolder != holder {
			return errExactSessionChanged
		}
		return nil
	}
	if outside {
		return errors.New("managed chat attachment names either a room membership or a box's exact session, not both")
	}
	ids := make([]string, len(chatAttachIdentityFlags))
	for i, flag := range chatAttachIdentityFlags {
		ids[i], _ = cmd.Flags().GetString(flag)
		if layout.ValidateIdentity(ids[i]) != nil {
			return errors.New("managed chat attachment requires room, member and box identities")
		}
	}
	store, err := controller.NativeChatStore()
	if err != nil {
		return err
	}
	r, err := store.Load()
	if err != nil {
		return err
	}
	boxes, err := newBoxStateResolver().ResolveSpace(cmd.Context(), space, boxstate.RuntimeInventory)
	if err != nil {
		return err
	}
	allowStart, _ := cmd.Flags().GetBool("chat-allow-start")
	generation, holder := chatAttachExpected(cmd)
	if (generation == 0) != (holder == "") || holder != "" && allowStart {
		return errors.New("an exact chat attachment needs its launch and holder and never starts a session")
	}
	if err := validateChatAttachIdentity(r, boxes, managedchat.AttachTarget{RoomID: ids[0], MemberID: ids[1], BoxID: ids[2], Box: args[0]}, allowStart); err != nil {
		return err
	}
	if holder != "" {
		// The lifecycle inventory has no session marker or launch: read the
		// selected box's own, under this lock.
		b, err := resolveChatSessionBox(cmd.Context(), space, args[0])
		if err != nil {
			return err
		}
		if err := validateChatAttachSession([]boxstate.Box{b}, args[0], generation, holder); err != nil {
			return err
		}
	}
	for _, box := range boxes {
		if box.Name == args[0] && box.Container != nil {
			details, err := container.New(space).Inspect(cmd.Context(), box.Name)
			if err != nil {
				return err
			}
			if !details.Running && !allowStart {
				return errors.New("participant box stopped during inspection; confirm starting it before attaching")
			}
			return agentbox.VerifyChatRuntime(box.Config, details)
		}
	}
	return nil
}

// A declaration alone retains the existing Pi attach contract. The original
// holder of new-session also carries its verified untracked launch selector.
func validateRecipeExistingAttach(cmd *cobra.Command, space, name string) error {
	flags := cmd.Flags()
	identity, _ := flags.GetString(recipeDeclarationFlag)
	declaration, selector, selected := strings.Cut(identity, ":")
	boxUse, _ := flags.GetBool("box-use")
	_, holder := chatAttachExpected(cmd)
	if !boxUse || layout.ValidateIdentity(declaration) != nil || holder == "" {
		return errors.New("an existing-holder recipe attachment requires box use, a declaration and a holder")
	}
	for _, name := range []string{"chat-generation", "chat-allow-start", sessionFlag, "exec", "interactive", "passthrough", chatViewFlag} {
		if flags.Changed(name) {
			return errors.New("an existing-holder recipe attachment cannot change the attach mode or start a session")
		}
	}
	box, err := resolveChatSessionBox(cmd.Context(), space, name)
	if err != nil {
		return err
	}
	if box.Name != name {
		return errExactSessionChanged
	}
	if selected {
		if selector == "" || selector != untrackedRecipeSelector(box) || box.Config.ID != declaration || box.Session.Holder != holder {
			return errExactSessionChanged
		}
		return nil
	}
	if existingPiRecipeLaunch(box, box.Config) != (recipeLaunch{Holder: holder, Declaration: declaration}) {
		return errExactSessionChanged
	}
	return nil
}

func existingPiRecipeLaunch(state boxstate.Box, cfg *agentbox.Config) recipeLaunch {
	if !runningPiHolder(state, cfg) || cfg.ID == "" {
		return recipeLaunch{}
	}
	// The matched holder's mode survives inventory encoding. A one-launch
	// override can differ from the saved default in Conversation.
	if state.Session.LaunchPolicy != "" {
		if state.Session.LaunchPolicy != agentbox.AgentSessionUnmanaged || state.Session.Tracked {
			return recipeLaunch{}
		}
	} else if !untrackedPiConversation(state.Conversation) {
		return recipeLaunch{}
	}
	return recipeLaunch{Holder: state.Session.Holder, Declaration: cfg.ID}
}

func runningPiHolder(state boxstate.Box, cfg *agentbox.Config) bool {
	return cfg != nil && agentprofile.BuiltinRecipeAdapter(agentprofile.AdapterOf(cfg.Agent)) == agentprofile.RecipeHolderExtension &&
		state.Runtime == boxstate.RuntimeRunning && state.Session.State == boxstate.SessionRunning && state.Session.Holder != ""
}

func untrackedPiConversation(st *agentsession.Status) bool {
	return st != nil && (st.Note == agentsession.Untracked || !st.Tracked && strings.HasPrefix(st.Policy, string(agentsession.PolicyUnmanaged)))
}

func validateChatAttachIdentity(r *managedchat.Room, boxes []boxstate.Box, expected managedchat.AttachTarget, allowStart bool) error {
	if r.ID != expected.RoomID || !r.Prepared || !r.RuntimeEnabled {
		return errors.New("managed room identity changed; inspect the participant again")
	}
	current, err := resolveChatAttachTarget(r, boxes, expected.MemberID)
	if err != nil {
		return err
	}
	if current.Box == "" || current.Box != expected.Box || current.BoxID != expected.BoxID || current.State == "revoked" {
		return errors.New("chat membership or box identity changed; refusing to attach a replacement")
	}
	if current.State != "running" && !allowStart {
		return errors.New("participant box is no longer running; confirm starting it before attaching")
	}
	return nil
}

// chatAttachOutside reads the guard of a box outside the chat: the space's
// disk and, when the box has one, its declaration ID. A guard given with an
// empty or invalid value, or a declaration ID without the disk, is refused.
func chatAttachOutside(cmd *cobra.Command) (disk, declaration string, outside bool, err error) {
	if cmd.Flags().Lookup("chat-disk-id") == nil {
		return "", "", false, nil
	}
	disk, _ = cmd.Flags().GetString("chat-disk-id")
	declaration, _ = cmd.Flags().GetString("chat-declaration-id")
	diskSet, declarationSet := cmd.Flags().Changed("chat-disk-id"), cmd.Flags().Changed("chat-declaration-id")
	switch {
	case !diskSet && !declarationSet:
		return "", "", false, nil
	case layout.ValidateIdentity(disk) != nil || declarationSet && layout.ValidateIdentity(declaration) != nil:
		// Also a declaration ID without the disk: the disk is then empty.
		return "", "", false, errors.New("an exact-session attach requires valid disk and declaration identities")
	}
	return disk, declaration, true, nil
}

// validateChatAttachOutside requires the space to be on the disk the chat
// row was read from, and the box to keep the declaration ID it had then
// (none when it had none is not checked). Anything else is a changed session.
func validateChatAttachOutside(b boxstate.Box, disk, declaration string) error {
	c := spaceenv.Current()
	if c == nil {
		return errors.New("an exact-session attach requires the native controller")
	}
	if c.DiskID != disk {
		return errChatSessionChanged
	}
	if declaration != "" && (b.Config == nil || b.Config.ID != declaration) {
		return errChatSessionChanged
	}
	return nil
}

// validateChatAttachSession requires the box's running session to be the
// exact launch and holder the person saw: the recorded launch is that
// generation, bound to that holder, and the running holder's marker is it.
func validateChatAttachSession(boxes []boxstate.Box, name string, generation uint64, holder string) error {
	for _, b := range boxes {
		if b.Name != name {
			continue
		}
		actualGeneration, actualHolder := provenLaunch(b)
		if actualHolder == "" || actualGeneration != generation || actualHolder != holder {
			return errChatSessionChanged
		}
		return nil
	}
	return errChatSessionChanged
}

// resolveChatSessionBox reads one box with its session marker and launch
// (the lifecycle inventory has neither).
var resolveChatSessionBox = func(ctx context.Context, space, name string) (boxstate.Box, error) {
	return newBoxStateResolver().ResolveOne(ctx, space, name, boxstate.RuntimeSummary)
}

// provenLaunch is the running launch the inventory proves for box, as
// verifiedLaunch has it: runtime and session running, the recorded launch
// launched and bound to the holder whose marker the running session
// carries. Anything less is none.
func provenLaunch(box boxstate.Box) (uint64, string) {
	return provenLaunchWithNote(box, "")
}

func provenLaunchWithNote(box boxstate.Box, allowedNote string) (uint64, string) {
	st := box.Conversation
	if box.Runtime != boxstate.RuntimeRunning || box.Session.State != boxstate.SessionRunning ||
		st == nil || (st.Note != "" && st.Note != allowedNote) || st.Launch == nil || st.Launch.State != agentsession.StateLaunched ||
		st.Launch.Holder == "" || st.Launch.Holder != box.Session.Holder {
		return 0, ""
	}
	return st.Launch.Generation, st.Launch.Holder
}
