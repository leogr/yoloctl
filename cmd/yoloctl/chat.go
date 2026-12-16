package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"slices"

	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/spaceenv"
	"github.com/leogr/yoloctl/internal/termio"
	"github.com/leogr/yoloctl/internal/vmwire"
	"github.com/spf13/cobra"
)

// Chat commands use typed controller operations. They neither boot a VM nor
// read declarations, native state or authentication material on the host.
func newChatCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "chat", Short: "Manage the space-owned collaboration room", Long: "Run yoloctl chat on the host to open the native chat view. Verified space operators can ensure, inspect, enroll, revoke, connect and disconnect participants in their current space. The human view and human nickname remain host operations. Enrollment is durable membership; connecting a named client is separate and does not arm an agent wake listener.", Args: cobra.NoArgs}
	cmd.PersistentFlags().String("space", defaultSpaceName, "Space hosting the managed room")
	chatIdentityFlags(cmd)
	cmd.Flags().String("catalog-read", "single", "Catalog read mode: single (desired manifest) or observed (includes runtime status)")
	cmd.Flags().Bool(termio.PassiveChatRestoreFlag, false, "Open a restored chat only when its room is ready")
	_ = cmd.Flags().MarkHidden(termio.PassiveChatRestoreFlag)
	cmd.RunE = runChatView
	ensure := &cobra.Command{Use: "ensure", Short: "Create or start the owned chat server and apply membership", Args: cobra.NoArgs}
	chatIdentityFlags(ensure)
	ensure.Flags().Bool("json", false, "Print observed desired and applied state as JSON")
	ensure.Flags().String("file-limit", "", "Set a stopped room's upload limit to 8MiB or 4MiB and start its server (host only)")
	ensure.Flags().Bool("restart", false, chatRestartFlagHelp)
	ensure.RunE = func(cmd *cobra.Command, _ []string) error {
		if restart, _ := cmd.Flags().GetBool("restart"); restart {
			return runChatRestart(cmd)
		}
		if cmd.Flags().Changed("file-limit") {
			return runChatFileLimit(cmd)
		}
		if jsonOutput, _ := cmd.Flags().GetBool("json"); !jsonOutput && recreateOfferInteractive(cmd) {
			// Interactive only: read the room's server, then offer before ensure.
			if status, err := callChatController(cmd.Context(), cmd, "chat.status", chatRuntimeRequest{}); err == nil {
				if err := offerChatServerRecreate(cmd, status, chatEnsureInput(cmd)); err != nil {
					return err
				}
			}
		}
		return runChatCommand(cmd, "chat.ensure", chatEnsureInput(cmd))
	}
	status := &cobra.Command{Use: "status", Short: "Inspect the room, server and pending member binds", Args: cobra.NoArgs}
	status.Flags().Bool("json", false, "Print observed desired and applied state as JSON")
	status.RunE = func(cmd *cobra.Command, _ []string) error {
		return runChatCommand(cmd, "chat.status", chatRuntimeRequest{})
	}
	enroll := &cobra.Command{Use: "enroll BOX", Short: "Enroll this declaration with a private room credential", Long: "Enroll a box without starting or replacing its container. The box needs yolo.chat.skill. A new member gets an invitation to #space unless you choose channels with --channel. Add --connect to connect one named client in a running box after enrollment and invitations succeed. A failed connection leaves the box enrolled. The agent manages its listener.", Args: cobra.ExactArgs(1)}
	revoke := &cobra.Command{Use: "revoke BOX|MEMBER_ID", Short: "Revoke a box's membership and disconnect its clients", Long: "Revoke a box's chat membership and disconnect its clients. A box name revokes its one active membership, even after the box was destroyed or replaced; a member ID from chat status revokes that immutable membership. An argument of 32 lowercase hex characters is always a member ID. The human member and the chat server are not box memberships and cannot be revoked. After the server revokes access, yoloctl removes that membership’s private chat files without replacing the container.", Args: cobra.ExactArgs(1)}
	for _, sub := range []*cobra.Command{enroll, revoke} {
		sub.Flags().Uint64("generation", 0, "Require this desired generation (default current generation under the native lock)")
		sub.Flags().Bool("json", false, "Print observed desired and applied state as JSON")
	}
	enroll.Flags().Bool("connect", false, "Connect a named AIRC client only after enrollment succeeds; the agent manages its wake listener")
	enroll.Flags().String("client", "space", "Named AIRC client for --connect (1–32 ASCII letters, digits, underscores or hyphens)")
	var enrollChannels []string
	enroll.Flags().StringArrayVar(&enrollChannels, "channel", nil, "Invite the new member to this channel instead of #space. Repeat for more channels.")
	_ = enroll.RegisterFlagCompletionFunc("channel", completeEnrollmentChannel)
	for _, name := range []string{"expect-box", "expect-disk", "expect-room", "expect-channel", "expect-airc-id"} {
		enroll.Flags().String(name, "", "Require the reviewed enrollment and channel identities")
		_ = enroll.Flags().MarkHidden(name)
	}
	enroll.Flags().Uint64("expect-generation", 0, "Require the reviewed desired generation")
	enroll.Flags().Bool("expect-new-member", false, "Require a declaration without an active membership")
	enroll.Flags().Bool("manage-access-child", false, "Let Manage observe an unresolved result")
	_ = enroll.Flags().MarkHidden("manage-access-child")
	_ = enroll.Flags().MarkHidden("expect-generation")
	_ = enroll.Flags().MarkHidden("expect-new-member")
	enroll.RunE = func(cmd *cobra.Command, args []string) error {
		return runReviewedChatEnrollment(cmd, args[0], slices.Clone(enrollChannels))
	}
	revoke.RunE = func(cmd *cobra.Command, args []string) error {
		g, _ := cmd.Flags().GetUint64("generation")
		status, err := callChatController(cmd.Context(), cmd, "chat.revoke", chatRuntimeRequest{MemberID: args[0], Generation: g})
		if err != nil {
			return err
		}
		if err := writeChatRevokedName(cmd, args[0], status); err != nil {
			return err
		}
		return writeChatStatus(cmd, status)
	}
	nickname := &cobra.Command{Use: "nickname NICK", Short: "Save your display nickname for the next chat connection", Long: "Save the human display nickname without changing authentication or member identity. Reconnect the human chat view to use it; existing clients, boxes and the server are not restarted.", Args: cobra.ExactArgs(1)}
	nickname.Flags().Uint64("generation", 0, "Require this desired generation (default current generation under the native lock)")
	nickname.Flags().Bool("json", false, "Print observed desired and applied state as JSON")
	nickname.RunE = func(cmd *cobra.Command, args []string) error {
		if err := managedchat.ValidateNickname(args[0]); err != nil {
			return err
		}
		g, _ := cmd.Flags().GetUint64("generation")
		if err := runChatCommand(cmd, "chat.nickname", chatRuntimeRequest{Nickname: args[0], Generation: g}); err != nil {
			return err
		}
		jsonOutput, _ := cmd.Flags().GetBool("json")
		if !jsonOutput {
			cliInfo(logging.Chat, "Nickname saved. Reconnect your human chat view to use it; existing connections keep their current nickname.")
			return nil
		}
		return nil
	}
	cmd.AddCommand(ensure, status, enroll, revoke, nickname, newChatChannelCmd(), newChatExportCmd())
	addChatParticipationCommands(cmd)
	return cmd
}

func runChatFileLimit(cmd *cobra.Command) error {
	value, _ := cmd.Flags().GetString("file-limit")
	var maxBytes int
	switch value {
	case "8MiB":
		maxBytes = vmwire.ChatArtifactLimit
	case "4MiB":
		maxBytes = vmwire.ChatArtifactDefaultLimit
	default:
		return errors.New("use --file-limit 8MiB or --file-limit 4MiB")
	}
	if cmd.Flags().Changed("box") || cmd.Flags().Changed("human") {
		return errors.New("omit --box and --human when changing an existing room's upload limit")
	}
	return runChatCommand(cmd, "chat.ensure", chatRuntimeRequest{ArtifactMaxBytes: maxBytes})
}

// runChatRestart sends the person's explicit restart alone, from the host.
func runChatRestart(cmd *cobra.Command) error {
	if cmd.Flags().Changed("box") || cmd.Flags().Changed("human") || cmd.Flags().Changed("file-limit") {
		return chatRestartMessage(chatRestartOptions)
	}
	space, _ := cmd.Flags().GetString("space")
	if chatRestartInBox() {
		if !cmd.Flags().Changed("space") {
			space = ""
		}
		return chatRestartHostError(space)
	}
	target, err := controllerTargetForCommand(cmd.Context(), cmd)
	if err != nil {
		return err
	}
	if target.Operator {
		return chatRestartHostError(target.Space)
	}
	var status managedchat.Status
	if err := callChatTargetInto(cmd.Context(), target, "chat.ensure", chatEnsurePayload{Restart: true}, &status, cmd.ErrOrStderr()); err != nil {
		return err
	}
	return writeChatStatus(cmd, status)
}

// chatRestartInBox reports a CLI running inside a box or the space VM.
var chatRestartInBox = func() bool {
	_, sandbox := os.LookupEnv("OPENSHELL_SANDBOX")
	return sandbox || spaceenv.Native() || os.Getenv(spaceenv.ContextEnv) != ""
}

func chatIdentityFlags(cmd *cobra.Command) {
	cmd.Flags().String("box", "", "Server box name on first creation (default chat); an unrelated box is never adopted")
	cmd.Flags().String("human", "", "Human display identity on first creation (default local user)")
}

func chatEnsureInput(cmd *cobra.Command) chatRuntimeRequest {
	box, _ := cmd.Flags().GetString("box")
	human, _ := cmd.Flags().GetString("human")
	return chatRuntimeRequest{ServerBox: box, Human: human, DefaultHuman: defaultChatHuman()}
}

// defaultChatHuman names the human for a room ensure creates, "" if unknown.
func defaultChatHuman() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

func callChatController(ctx context.Context, cmd *cobra.Command, method string, input chatRuntimeRequest) (managedchat.Status, error) {
	var result managedchat.Status
	err := callChatControllerInto(ctx, cmd, method, input, &result)
	return result, err
}

func callChatControllerInto(ctx context.Context, cmd *cobra.Command, method string, input any, result any) error {
	target, err := controllerTargetForCommand(ctx, cmd)
	if err != nil {
		return err
	}
	return callChatTargetInto(ctx, target, method, input, result, cmd.ErrOrStderr())
}

// callChatTargetInto keeps finite CLI diagnostics and interactive captures separate.
func callChatTargetInto(ctx context.Context, target controllerTarget, method string, input any, result any, errw io.Writer) error {
	raw, err := chatTargetReply(ctx, target, method, input, errw)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, result); err != nil {
		return errors.New("invalid managed chat controller response")
	}
	return nil
}

func chatTargetReply(ctx context.Context, target controllerTarget, method string, input any, errw io.Writer) ([]byte, error) {
	return chatTargetReplyForID(ctx, target, rand.Text(), method, input, errw)
}

func chatTargetReplyForID(ctx context.Context, target controllerTarget, id, method string, input any, errw io.Writer) ([]byte, error) {
	if target.Operator && !operatorChatMethod(method) {
		return nil, errors.New("this managed chat operation requires the human host endpoint")
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	req := controller.Request{ID: id, Method: method, Space: target.Space, Dash: -1, Payload: payload}
	var raw bytes.Buffer
	err = target.Call(ctx, req, controller.ClientIO{Out: &boundedChatWriter{Out: &raw, Remaining: 2 << 20}, Err: errw})
	if err != nil && !controllerOperations[method].Mutates && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return raw.Bytes(), err
}

func runChatCommand(cmd *cobra.Command, method string, input chatRuntimeRequest) error {
	status, err := callChatController(cmd.Context(), cmd, method, input)
	if err != nil {
		return err
	}
	return writeChatStatus(cmd, status)
}

// writeChatRevokedName names the ID a box-name revoke resolved. Enrollment
// appends and refuses a reused name until its active membership is revoked,
// so the newest membership of that name is the one just revoked. An ID
// argument keeps the plain status output.
func writeChatRevokedName(cmd *cobra.Command, arg string, status managedchat.Status) error {
	if jsonOutput, _ := cmd.Flags().GetBool("json"); jsonOutput || layout.ValidateIdentity(arg) == nil || status.Room == nil {
		return nil
	}
	for i := len(status.Room.Members) - 1; i >= 0; i-- {
		if m := status.Room.Members[i]; m.Name == arg {
			cliInfo(logging.Chat, "Revoked chat member %s (ID %s).", m.Name, m.ID)
			return nil
		}
	}
	return nil
}

func writeChatStatus(cmd *cobra.Command, status managedchat.Status) error {
	jsonOutput, _ := cmd.Flags().GetBool("json")
	if jsonOutput {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(status)
	}
	if status.Room == nil {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No managed room. Create it with: yoloctl chat ensure")
		return err
	}
	state := "pending"
	if status.RuntimeApplied {
		state = "applied"
	} else if status.ServerReady {
		state = "server ready; participant changes pending"
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s on %s: %s (desired generation %d)\n", status.Room.Channel, status.Room.Server.Name, state, status.Room.Generation); err != nil {
		return err
	}
	if s := status.Server; s != nil && s.RecreatePending {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  server %s: %s\n", status.Room.Server.Name, s.Reason); err != nil {
			return err
		}
	}
	for _, member := range status.Members {
		kind := "enrolled"
		if member.Revoked {
			kind = "revoked"
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  %s  %s  %s\n", member.Name, member.ID, kind); err != nil {
			return err
		}
	}
	for _, pending := range status.Pending {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "  pending:", pending); err != nil {
			return err
		}
	}
	return nil
}
