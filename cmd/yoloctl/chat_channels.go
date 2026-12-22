package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/spf13/cobra"
)

type chatChannelRequest struct {
	DiskID      string                      `json:"disk_id,omitempty"`
	AIRCID      string                      `json:"airc_id,omitempty"`
	RoomID      string                      `json:"room_id,omitempty"`
	Channel     string                      `json:"channel,omitempty"`
	ChannelID   string                      `json:"channel_id,omitempty"`
	MemberID    string                      `json:"member_id,omitempty"`
	BoxID       string                      `json:"box_id,omitempty"`
	Generation  uint64                      `json:"generation,omitempty"`
	Members     []managedchat.ChannelMember `json:"members,omitzero"`
	Coordinator *managedchat.ChannelMember  `json:"coordinator,omitempty"`
	// Confirm is the explicit --yes of a deletion; it is required and true.
	Confirm bool `json:"confirm,omitempty"`
}

type chatChannelPendingLifecycle struct {
	Action    managedchat.ChannelLifecycleAction `json:"action"`
	ChannelID string                             `json:"channel_id"`
	Name      string                             `json:"name"`
}

type chatChannelSnapshot struct {
	LiveAccess        bool                                `json:"live_access,omitempty"`
	AccessGroup       *chatChannelGroupOutcome            `json:"access_group,omitempty"`
	AccessChange      *chatChannelAccessOutcome           `json:"access_change,omitempty"`
	ChannelAccess     map[string]compactChatChannelAccess `json:"channel_access,omitempty"`
	RoomID            string                              `json:"room_id"`
	DiskID            string                              `json:"disk_id"`
	Generation        uint64                              `json:"generation"`
	DefaultChannel    string                              `json:"default_channel"`
	Channels          []managedchat.Channel               `json:"channels"`
	ArchivedChannels  []managedchat.Channel               `json:"archived_channels,omitempty"`
	Operators         map[string][]string                 `json:"operators,omitempty"`
	EligibleOperators []string                            `json:"eligible_operators,omitempty"`
	// DeletedChannels are identity records only, never content or access.
	DeletedChannels   []managedchat.DeletedChannel    `json:"deleted_channels,omitempty"`
	Identities        []managedchat.BootstrapIdentity `json:"identities"`
	RuntimeApplied    bool                            `json:"runtime_applied"`
	AppliedGeneration uint64                          `json:"applied_generation,omitempty"`
	Pending           []string                        `json:"pending,omitempty"`
	PendingLifecycle  *chatChannelPendingLifecycle    `json:"pending_lifecycle,omitempty"`
}

func chatChannelMethod(method string) bool {
	switch method {
	case "chat.channel.list", "chat.channel.catalog", "chat.channel.create", "chat.channel.add", "chat.channel.remove", "chat.channel.open", "chat.channel.close", "chat.channel.delete", "chat.channel.archive", "chat.channel.restore", "chat.channel.purge":
		return true
	}
	return false
}

func newChatChannelCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "channel", Short: "Manage channels and per-agent channel access", Args: cobra.NoArgs}
	list := &cobra.Command{Use: "list", Short: "Show the channel catalog and current access", Args: cobra.NoArgs}
	list.Flags().Bool("json", false, "Print channel identities, current access and applied status as JSON")
	list.Flags().Bool("catalog-only", false, "Read one desired catalog without checking server application")
	list.RunE = func(cmd *cobra.Command, _ []string) error {
		return runChatChannelList(cmd, callChatControllerInto)
	}

	create := &cobra.Command{Use: "create NAME", Short: "Create a channel for the human and explicitly selected enrolled boxes", Args: cobra.ExactArgs(1)}
	archive := &cobra.Command{Use: "archive NAME", Short: "Close a channel and retain its history", Args: cobra.ExactArgs(1)}
	restore := &cobra.Command{Use: "restore NAME", Short: "Reopen archived history for the selected members", Args: cobra.ExactArgs(1)}
	purge := &cobra.Command{Use: "purge NAME", Short: "Permanently remove archived history, pins and published files", Args: cobra.ExactArgs(1)}
	purge.Flags().Bool("yes", false, "Confirm permanent removal of archived history, pins and files")
	for _, sub := range []*cobra.Command{create, restore} {
		sub.Flags().StringArray("member", nil, "Invite an enrolled box after creating or restoring the restricted channel. Repeat for more boxes.")
		sub.Flags().StringArray("expect-selected", nil, "Require the reviewed membership and declaration IDs of each invitee")
		_ = sub.Flags().MarkHidden("expect-selected")
		sub.Flags().String("coordinator", "", "Check that this selected member already qualifies as a channel operator")
	}
	add := &cobra.Command{Use: "add BOX CHANNEL", Short: "Grant access to retained history and invite the box. An invitation applied after removal restores access.", Args: cobra.ExactArgs(2)}
	remove := &cobra.Command{Use: "remove BOX CHANNEL", Short: "Remove access to a restricted channel and disconnect this account’s sessions from it.", Args: cobra.ExactArgs(2)}
	open := &cobra.Command{Use: "open CHANNEL", Short: "Open to room", Args: cobra.ExactArgs(1)}
	close := &cobra.Command{Use: "close CHANNEL", Short: "Close and keep joined accounts", Args: cobra.ExactArgs(1)}
	close.Flags().Bool("keep-joined", false, "Keep existing grants and grant access to every account joined when the channel closes.")
	for _, sub := range []*cobra.Command{open, close} {
		sub.Flags().Bool("confirmed-access", false, "Apply an explicitly reviewed channel mode change")
		_ = sub.Flags().MarkHidden("confirmed-access")
	}
	for _, sub := range []*cobra.Command{create, archive, restore, purge, add, remove, open, close} {
		sub.Flags().String("expect-room", "", "Require the room identity shown in the reviewed catalog")
		sub.Flags().String("expect-disk", "", "Require the disk identity shown in the reviewed catalog")
		sub.Flags().Uint64("expect-generation", 0, "Require the generation shown in the reviewed catalog")
	}
	for _, sub := range []*cobra.Command{archive, restore, purge, add, remove, open, close} {
		sub.Flags().String("expect-channel", "", "Require the immutable channel identity shown in the reviewed catalog")
		sub.Flags().String("expect-airc-id", "", "Require the server lifecycle UUID shown in the reviewed catalog")
	}
	for _, sub := range []*cobra.Command{create, add, remove, archive, restore, purge, open, close} {
		sub.Flags().Uint64("generation", 0, "Require this desired generation (default the catalog read immediately before this change)")
		sub.Flags().Bool("json", false, "Print channel identities, current access and applied status as JSON")
		sub.Flags().Bool("manage-access-child", false, "Present the bound result in the parent Manage dialog")
		_ = sub.Flags().MarkHidden("manage-access-child")
		sub.RunE = runChatChannelMutation
	}
	for _, sub := range []*cobra.Command{add, remove} {
		sub.Flags().String("expect-member", "", "Require the reviewed immutable membership")
		sub.Flags().String("expect-box", "", "Require the reviewed immutable box declaration")
		sub.ValidArgsFunction = completeChatChannelMember
	}
	for _, sub := range []*cobra.Command{archive, restore, purge, open, close} {
		sub.ValidArgsFunction = completeChatChannelName
	}
	del := &cobra.Command{Use: "delete NAME", Short: "Permanently delete a channel with its history, attachments and settings", Args: cobra.ExactArgs(1)}
	del.Long = "Delete a channel from the managed room and purge everything the chat server stored for it: messages, published and staged attachments, bans, topic and moderation. Joined sessions are removed from it; every other channel and connection continues. There is no restore. #space cannot be deleted. A later channel with the same name starts empty, with a new identity."
	del.Flags().Uint64("generation", 0, "Require this desired generation (default the catalog read immediately before this change)")
	del.Flags().Bool("json", false, "Print channel identities, current access and applied status as JSON")
	del.Flags().Bool("yes", false, "Confirm permanent deletion of the channel and everything stored for it")
	del.RunE = runChatChannelMutation
	del.ValidArgsFunction = completeChatChannelName
	cmd.AddCommand(list, create, add, remove, del, archive, restore, purge, open, close)
	return cmd
}

func channelRequestFromSnapshot(snapshot chatChannelSnapshot, action string, args []string, generation uint64, selected ...string) (chatChannelRequest, error) {
	input := chatChannelRequest{RoomID: snapshot.RoomID, Generation: generation}
	if input.Generation == 0 {
		input.Generation = snapshot.Generation
	}
	name := args[len(args)-1]
	channel, err := managedchat.NormalizeChannelName(name)
	if err != nil {
		return input, err
	}
	if action == "create" && channel == managedchat.DefaultChannel && len(selected) != 0 {
		return input, managedchat.ErrDefaultChannelRoster
	}
	if action == "create" || action == "restore" {
		input.Members = make([]managedchat.ChannelMember, 0, len(selected))
		for _, name := range selected {
			member, err := channelMemberFromSnapshot(snapshot, name)
			if err != nil {
				return input, err
			}
			input.Members = append(input.Members, member)
		}
		if err := managedchat.ValidateChannelMembers(input.Members); err != nil {
			return input, err
		}
	}
	if action == "create" {
		if snapshot.LiveAccess {
			input.DiskID = snapshot.DiskID
		}
		input.Channel = channel
		return input, nil
	}
	channels := snapshot.Channels
	if action == "restore" || action == "purge" {
		channels = snapshot.ArchivedChannels
	}
	if channel == snapshot.DefaultChannel && (action == "archive" || action == "restore" || action == "purge") {
		return input, errors.New("the default channel #space cannot be archived, restored or purged")
	}
	for _, c := range channels {
		if c.Name == channel {
			input.ChannelID = c.ID
			if snapshot.LiveAccess {
				input.AIRCID = c.AIRCID
			}
		}
	}
	if input.ChannelID == "" {
		return input, errors.New("channel is not in the managed catalog")
	}
	if snapshot.LiveAccess {
		input.DiskID = snapshot.DiskID
		if action == "open" || action == "close" {
			return input, nil
		}
	}
	if action == "delete" {
		if channel == snapshot.DefaultChannel {
			return input, errors.New("the default channel #space cannot be deleted")
		}
		input.Confirm = true
		return input, nil
	}
	if action == "archive" || action == "restore" || action == "purge" {
		input.Confirm = action == "purge"
		return input, nil
	}
	member, err := channelMemberFromSnapshot(snapshot, args[0])
	input.MemberID, input.BoxID = member.MemberID, member.BoxID
	return input, err
}

// requireSettledChannel names the remedy for an active channel whose creation
// was interrupted before the server's channel ID was saved: chat ensure
// records it. The request cannot be sent without that ID.
func requireSettledChannel(space string, snapshot chatChannelSnapshot, input chatChannelRequest) error {
	if !snapshot.LiveAccess || input.AIRCID != "" {
		return nil
	}
	for _, c := range snapshot.Channels {
		if c.ID == input.ChannelID {
			return fmt.Errorf("Channel %s is not completely set up. Run yoloctl chat ensure --space %s, then try again.", c.Name, space) //nolint:staticcheck // Approved user-facing copy.
		}
	}
	return nil
}

func channelMemberFromSnapshot(snapshot chatChannelSnapshot, name string) (managedchat.ChannelMember, error) {
	for _, identity := range snapshot.Identities {
		if identity.Name == name && identity.Role == "member" && !identity.Revoked && identity.ID != "" && identity.BoxID != "" {
			return managedchat.ChannelMember{MemberID: identity.ID, BoxID: identity.BoxID}, nil
		}
	}
	return managedchat.ChannelMember{}, fmt.Errorf("box %q has no active managed-room enrollment", name)
}

func runChatChannelMutation(cmd *cobra.Command, args []string) error {
	generation, _ := cmd.Flags().GetUint64("generation")
	if cmd.Flags().Changed("generation") && generation == 0 {
		return asUserError(errors.New("generation must be positive"))
	}
	if cmd.Flags().Changed("expect-generation") {
		expected, _ := cmd.Flags().GetUint64("expect-generation")
		if expected == 0 || (generation != 0 && generation != expected) {
			return asUserError(errors.New("expected generation must be positive and agree with --generation"))
		}
		generation = expected
	}
	if cmd.Name() == "purge" {
		if yes, _ := cmd.Flags().GetBool("yes"); !yes {
			return asUserError(fmt.Errorf("purging %s permanently removes its archived history, pins and files; rerun with --yes", args[0]))
		}
	}
	if cmd.Name() == "delete" {
		if yes, _ := cmd.Flags().GetBool("yes"); !yes {
			return asUserError(fmt.Errorf("deleting %s permanently removes its history, attachments and settings; rerun with --yes", args[0]))
		}
	}
	mode := cmd.Name() == "open" || cmd.Name() == "close"
	if cmd.Name() == "close" {
		if keep, _ := cmd.Flags().GetBool("keep-joined"); !keep {
			return asUserError(errors.New("chat channel close requires --keep-joined"))
		}
	}
	target, err := controllerTargetForCommand(cmd.Context(), cmd)
	if err != nil {
		return err
	}
	var snapshot chatChannelSnapshot
	if err := callChatTargetInto(cmd.Context(), target, "chat.channel.list", chatChannelRequest{}, &snapshot, cmd.ErrOrStderr()); err != nil {
		return err
	}
	if expected, _ := cmd.Flags().GetString("expect-room"); cmd.Flags().Changed("expect-room") && expected != snapshot.RoomID {
		return asUserError(errors.New("room identity changed; review the catalog again"))
	}
	if generation != 0 && generation != snapshot.Generation {
		return asUserError(errors.New("channel generation changed; review the catalog again"))
	}
	var selected []string
	if cmd.Name() == "create" || cmd.Name() == "restore" {
		selected, _ = cmd.Flags().GetStringArray("member")
	}
	input, err := channelRequestFromSnapshot(snapshot, cmd.Name(), args, generation, selected...)
	if err == nil {
		err = requireSettledChannel(target.Space, snapshot, input)
	}
	if err != nil {
		return asUserError(err)
	}
	if cmd.Flags().Changed("expect-selected") {
		expected, _ := cmd.Flags().GetStringArray("expect-selected")
		if len(expected) != len(input.Members) {
			return asUserError(errors.New("the reviewed invitees changed; review the catalog again"))
		}
		for i, member := range input.Members {
			if member.MemberID+"/"+member.BoxID != expected[i] {
				return asUserError(errors.New("the reviewed invitees changed; review the catalog again"))
			}
		}
	}
	if expected, _ := cmd.Flags().GetString("expect-channel"); cmd.Flags().Changed("expect-channel") && expected != input.ChannelID {
		return asUserError(errors.New("channel identity changed; review the catalog again"))
	}
	for _, expectation := range []struct{ flag, value string }{
		{"expect-disk", snapshot.DiskID}, {"expect-airc-id", input.AIRCID},
		{"expect-member", input.MemberID}, {"expect-box", input.BoxID},
	} {
		if cmd.Flags().Changed(expectation.flag) {
			got, _ := cmd.Flags().GetString(expectation.flag)
			if got == "" || got != expectation.value {
				return asUserError(errors.New("reviewed channel access identity changed; review the catalog again"))
			}
		}
	}
	if mode {
		if !snapshot.LiveAccess {
			return asUserError(errors.New("changing access mode requires the matched managed chat upgrade"))
		}
		approved, err := confirmChannelModeChange(cmd, snapshot, input)
		if err != nil || !approved {
			return err
		}
		input.Confirm = true
	}
	if cmd.Flags().Changed("coordinator") {
		name, _ := cmd.Flags().GetString("coordinator")
		coordinator, err := channelMemberFromSnapshot(snapshot, name)
		if err != nil {
			return asUserError(err)
		}
		input.Coordinator = &coordinator
	}
	if snapshot.LiveAccess {
		if _, access := channelAccessAction("chat.channel." + cmd.Name()); access || cmd.Name() == "create" || cmd.Name() == "restore" {
			return runChannelAccessMutation(cmd, input)
		}
	}
	if err := callChatControllerInto(cmd.Context(), cmd, "chat.channel."+cmd.Name(), input, &snapshot); err != nil {
		return err // no automatic retry after a race or lost mutation reply
	}
	return printChatChannelSnapshot(cmd, snapshot)
}

func printChatChannelSnapshot(cmd *cobra.Command, snapshot chatChannelSnapshot) error {
	jsonOutput, _ := cmd.Flags().GetBool("json")
	if jsonOutput && snapshot.LiveAccess {
		return printLiveChannelJSON(cmd.OutOrStdout(), snapshot)
	}
	if jsonOutput {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(snapshot)
	}
	if group := snapshot.AccessGroup; group != nil {
		return printChannelAccessGroup(cmd.OutOrStdout(), group)
	}
	if action := snapshot.AccessChange; action != nil {
		return printChannelAccessOutcome(cmd.OutOrStdout(), action)
	}
	state := "pending"
	if snapshot.RuntimeApplied {
		state = "applied"
	}
	if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Channels: %s (desired generation %d)\n", state, snapshot.Generation); err != nil {
		return err
	}
	for _, channel := range snapshot.Channels {
		if snapshot.LiveAccess {
			if err := printLiveChannel(cmd.OutOrStdout(), channel, snapshot.ChannelAccess[channel.ID]); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  %s  %s  %d permitted identities\n", channel.Name, channel.ID, len(channel.Members)); err != nil {
			return err
		}
	}
	for _, channel := range snapshot.ArchivedChannels {
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  %s  %s  archived · %d saved identities\n", channel.Name, channel.ID, len(channel.Members)); err != nil {
			return err
		}
	}
	if n := len(snapshot.DeletedChannels); n > 0 {
		last := snapshot.DeletedChannels[n-1]
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  %d deleted channel identities (latest %s %s at generation %d)\n", n, last.Name, last.ID, last.Generation); err != nil {
			return err
		}
	}
	for _, pending := range snapshot.Pending {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), "  pending:", pending); err != nil {
			return err
		}
	}
	return nil
}

// completeChatChannelName reads the channel names eligible for the selected action.
func completeChatChannelName(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
	defer cancel()
	var snapshot chatDesiredCatalog
	if err := callChatControllerInto(ctx, cmd, "chat.channel.catalog", struct{}{}, &snapshot); err != nil {
		return nil, cobra.ShellCompDirectiveError | cobra.ShellCompDirectiveNoFileComp
	}
	return chatChannelNameCandidates(chatChannelSnapshot{Channels: snapshot.Channels, ArchivedChannels: snapshot.ArchivedChannels, DefaultChannel: snapshot.DefaultChannel}, cmd.Name(), prefix), cobra.ShellCompDirectiveNoFileComp
}

func chatChannelNameCandidates(snapshot chatChannelSnapshot, action, prefix string) []string {
	channels := snapshot.Channels
	if action == "restore" || action == "purge" {
		channels = snapshot.ArchivedChannels
	}
	var candidates []string
	for _, channel := range channels {
		name := channel.Name
		if name == snapshot.DefaultChannel && action != "open" && action != "close" {
			continue
		}
		if !strings.HasPrefix(prefix, "#") {
			name = strings.TrimPrefix(name, "#")
		}
		if strings.HasPrefix(name, strings.ToLower(prefix)) {
			candidates = append(candidates, name)
		}
	}
	return candidates
}

func completeChatChannelMember(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 1 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
	defer cancel()
	var snapshot chatDesiredCatalog
	if err := callChatControllerInto(ctx, cmd, "chat.channel.catalog", struct{}{}, &snapshot); err != nil {
		return nil, cobra.ShellCompDirectiveError | cobra.ShellCompDirectiveNoFileComp
	}
	var candidates []string
	if len(args) == 0 {
		for _, identity := range snapshot.Identities {
			if identity.Role == "member" && !identity.Revoked && strings.HasPrefix(identity.Name, prefix) {
				candidates = append(candidates, identity.Name)
			}
		}
	} else {
		for _, channel := range snapshot.Channels {
			name := channel.Name
			if !strings.HasPrefix(prefix, "#") {
				name = strings.TrimPrefix(name, "#")
			}
			if strings.HasPrefix(name, strings.ToLower(prefix)) {
				candidates = append(candidates, name)
			}
		}
	}
	return candidates, cobra.ShellCompDirectiveNoFileComp
}

func readChatChannelCatalogTarget(ctx context.Context, target controllerTarget) (chatstream.Catalog, error) {
	var snapshot chatChannelSnapshot
	tail := &stderrTail{}
	if err := callChatTargetInto(ctx, target, "chat.channel.list", chatChannelRequest{}, &snapshot, tail); err != nil {
		return chatstream.Catalog{}, tail.finishSpace(target.Space, "chat catalog", err)
	}
	if err := tail.finishSpace(target.Space, "chat catalog", nil); err != nil {
		return chatstream.Catalog{}, err
	}
	return chatChannelCatalog(snapshot), nil
}

func chatChannelCatalog(snapshot chatChannelSnapshot) chatstream.Catalog {
	schema := 2
	if snapshot.LiveAccess {
		schema = managedchat.LiveAccessRoomSchema
	}
	header := chatstream.Header{Event: "managed-room", Channel: snapshot.DefaultChannel, Bootstrap: managedchat.Bootstrap{
		Schema: schema, RoomID: snapshot.RoomID, DiskID: snapshot.DiskID, Generation: snapshot.Generation,
		DefaultChannel: snapshot.DefaultChannel, Channels: snapshot.Channels, Identities: snapshot.Identities,
		DeletedChannels: snapshot.DeletedChannels, ArchivedChannels: snapshot.ArchivedChannels,
	}}
	for _, identity := range snapshot.Identities {
		if identity.Role == "human" && !identity.Revoked {
			header.HumanAccount, header.SelfAccount, header.Nick = identity.Account, identity.Account, identity.Nick
		}
	}
	return chatstream.Catalog{Header: header, RuntimeApplied: snapshot.RuntimeApplied, Pending: snapshot.Pending}
}

// Keep the legacy list response and output unchanged unless explicitly selected.
func runChatChannelList(cmd *cobra.Command, call func(context.Context, *cobra.Command, string, any, any) error) error {
	if desired, _ := cmd.Flags().GetBool("catalog-only"); desired {
		var snapshot chatDesiredCatalog
		if err := call(cmd.Context(), cmd, "chat.channel.catalog", struct{}{}, &snapshot); err != nil {
			return err
		}
		return printDesiredChatCatalog(cmd, snapshot)
	}
	var snapshot chatChannelSnapshot
	if err := call(cmd.Context(), cmd, "chat.channel.list", chatChannelRequest{}, &snapshot); err != nil {
		return err
	}
	return printChatChannelSnapshot(cmd, snapshot)
}
