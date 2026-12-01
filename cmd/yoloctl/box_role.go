package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxrole"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/boxtemplate"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/hostcatalog"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/safepath"
	"github.com/leogr/yoloctl/internal/spacelock"
	"github.com/spf13/cobra"
)

func newBoxRoleCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "role", Short: "Import, inspect and assign box role instructions"}
	cmd.AddCommand(newBoxRoleShowCmd(), newBoxRoleAssignCmd(), newBoxRoleImportCmd())
	return cmd
}

type roleTarget struct {
	Space     string `json:"space"`
	Box       string `json:"box"`
	DiskID    string `json:"disk_id,omitempty"`
	RoomID    string `json:"room_id,omitempty"`
	Channel   string `json:"channel,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
	MemberID  string `json:"member_id,omitempty"`
	BoxID     string `json:"box_id,omitempty"`
}

type boxRoleView struct {
	roleTarget
	Assignment *boxrole.Snapshot `json:"assignment,omitempty"`
	Default    *boxrole.Snapshot `json:"default_role,omitempty"`
	Delivery   string            `json:"delivery,omitempty"`
}

func boxRoleArgs(_ *cobra.Command, args []string) error {
	if len(args) != 1 {
		return errors.New("specify one box")
	}
	return validateAgentboxName(args[0])
}

func newBoxRoleShowCmd() *cobra.Command {
	var space, channel string
	var asJSON bool
	cmd := &cobra.Command{
		Use: "show BOX", Short: "Show the box's default role and optional channel assignment",
		Args: boxRoleArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := resolveSpaceFlag(cmd, &space); err != nil {
				return err
			}
			cfg, err := agentbox.Load(space, args[0])
			if err != nil {
				return err
			}
			view := boxRoleView{roleTarget: roleTarget{Space: space, Box: cfg.Name, BoxID: cfg.ID}, Default: cfg.DefaultRole}
			if channel != "" {
				store, err := nativeChatStoreFn()
				if err != nil {
					return err
				}
				room, err := store.Load()
				if err != nil {
					return err
				}
				target, err := findRoleTarget(cfg, room, channel)
				if err != nil {
					return err
				}
				view.roleTarget = target
				view.Assignment = room.ChannelRole(target.ChannelID, target.MemberID, target.BoxID)
				if target.MemberID != "" {
					view.Delivery, err = store.ChannelRoleDelivery(room, target.ChannelID, target.MemberID, target.BoxID, view.Assignment)
					if err != nil {
						return err
					}
				}
			}
			if asJSON {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(view)
			}
			return printBoxRole(cmd.OutOrStdout(), view)
		},
	}
	cmd.Flags().StringVar(&space, "space", defaultSpaceName, "Space containing the box")
	cmd.Flags().StringVar(&channel, "channel", "", "Include the box's role in this managed channel")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the role and identities as JSON")
	return cmd
}

func printBoxRole(out io.Writer, view boxRoleView) error {
	if view.Delivery != "" {
		if _, err := fmt.Fprintf(out, "Channel role delivery: %s\n", view.Delivery); err != nil {
			return err
		}
	}
	if view.Assignment != nil {
		if _, err := fmt.Fprintf(out, "%s assignment (%s)\n%s\n", view.Channel, view.Assignment.Source, view.Assignment.Text); err != nil {
			return err
		}
	}
	if view.Default != nil {
		_, err := fmt.Fprintf(out, "Default role (%s)\n%s\n", view.Default.Source, view.Default.Text)
		return err
	}
	if view.Assignment == nil {
		_, err := fmt.Fprintln(out, "No role assigned.")
		return err
	}
	return nil
}

func findRoleTarget(cfg *agentbox.Config, room *managedchat.Room, channel string) (roleTarget, error) {
	channel, err := managedchat.NormalizeChannelName(channel)
	if err != nil {
		return roleTarget{}, err
	}
	catalog := room.ChannelCatalog()
	i := slices.IndexFunc(catalog, func(c managedchat.Channel) bool { return c.Name == channel })
	if i < 0 {
		return roleTarget{}, errors.New("channel is not active in this room")
	}
	target := roleTarget{Space: cfg.Space, Box: cfg.Name, BoxID: cfg.ID, DiskID: room.DiskID, RoomID: room.ID, Channel: channel, ChannelID: catalog[i].ID}
	for _, m := range room.Members {
		if !m.Revoked && m.Name == cfg.Name && m.BoxID == cfg.ID && slices.Contains(catalog[i].Members, m.ID) {
			target.MemberID = m.ID
			break
		}
	}
	return target, nil
}

type assignRoleOptions struct {
	space, channel, reference, channelID, memberID, boxID string
	clear, json                                           bool
}

type boxRoleReceipt struct {
	roleTarget
	Generation uint64 `json:"applied_generation"`
	Source     string `json:"source,omitempty"`
	Digest     string `json:"digest,omitempty"`
	Delivery   string `json:"delivery"`
}

var acquireBoxRoleLock = spacelock.Acquire

func newBoxRoleAssignCmd() *cobra.Command {
	var opts assignRoleOptions
	cmd := &cobra.Command{
		Use: "assign BOX", Short: "Assign or clear instructions for an applied channel membership",
		Args: boxRoleArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := resolveSpaceFlag(cmd, &opts.space); err != nil {
				return err
			}
			receipt, err := assignBoxRole(cmd.Context(), args[0], opts)
			if receipt.Delivery != "" {
				if opts.json {
					return errors.Join(err, json.NewEncoder(cmd.OutOrStdout()).Encode(receipt))
				}
				_, writeErr := fmt.Fprintf(cmd.OutOrStdout(), "%s %s role delivery: %s\n", receipt.Channel, receipt.Box, receipt.Delivery)
				return errors.Join(err, writeErr)
			}
			return err
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&opts.space, "space", defaultSpaceName, "Space containing the box")
	flags.StringVar(&opts.channel, "channel", "", "Managed channel of the applied membership")
	flags.StringVar(&opts.reference, "role", "", "Qualified role reference to assign")
	flags.BoolVar(&opts.clear, "no-role", false, "Clear the existing channel role")
	flags.StringVar(&opts.channelID, "expect-channel", "", "Channel ID from the applied membership receipt")
	flags.StringVar(&opts.memberID, "expect-member", "", "Member ID from the applied membership receipt")
	flags.StringVar(&opts.boxID, "expect-box", "", "Box declaration ID from the applied membership receipt")
	flags.BoolVar(&opts.json, "json", false, "Print the assignment receipt as JSON")
	return cmd
}

func assignBoxRole(ctx context.Context, box string, opts assignRoleOptions) (_ boxRoleReceipt, result error) {
	if opts.clear == (opts.reference != "") || opts.channel == "" {
		return boxRoleReceipt{}, errors.New("specify --channel and either --role REF or --no-role")
	}
	for _, id := range []string{opts.channelID, opts.memberID, opts.boxID} {
		if err := layout.ValidateIdentity(id); err != nil {
			return boxRoleReceipt{}, errors.New("role assignment requires --expect-channel, --expect-member and --expect-box from the applied membership")
		}
	}
	store, err := nativeChatStoreFn()
	if err != nil {
		return boxRoleReceipt{}, err
	}
	root, err := templateCatalogRoot()
	if err != nil {
		return boxRoleReceipt{}, err
	}
	var role *boxrole.Snapshot
	if !opts.clear {
		role, err = boxtemplate.LoadRole(root, opts.reference)
		if err != nil {
			return boxRoleReceipt{}, catalogLookupError(root, boxtemplate.RoleKind, opts.reference, err)
		}
	}
	unlock, err := acquireBoxRoleLock(ctx, opts.space, true)
	if err != nil {
		return boxRoleReceipt{}, err
	}
	defer unlock()
	publicationFailed := false
	defer completeBeforeUnlock(ctx, &result, &publicationFailed)
	if principal := currentControllerPrincipal(ctx); !principal.Admin() {
		if err := checkOperatorPrincipal(ctx, principal); err != nil {
			return boxRoleReceipt{}, err
		}
	}
	cfg, err := agentbox.Load(opts.space, box)
	if err != nil {
		return boxRoleReceipt{}, err
	}
	boxes, err := newBoxStateResolver().ResolveSpace(ctx, opts.space, boxstate.RuntimeInventory)
	if err != nil {
		return boxRoleReceipt{}, err
	}
	status, err := observeManagedChat(ctx, store, boxes)
	if err != nil {
		return boxRoleReceipt{}, err
	}
	if !hasAppliedRoleACL(status) {
		return boxRoleReceipt{}, errors.New("verify applied channel access with chat channel list or repair it with chat ensure before assigning a role")
	}
	if err := agentbox.CheckChatMigration(store, status.Room); err != nil {
		return boxRoleReceipt{}, err
	}
	target, err := findRoleTarget(cfg, status.Room, opts.channel)
	if err != nil {
		return boxRoleReceipt{}, err
	}
	if target.ChannelID != opts.channelID || target.MemberID != opts.memberID || target.BoxID != opts.boxID {
		return boxRoleReceipt{}, errors.New("channel, applied member or declaration changed since the membership receipt")
	}
	if err := controller.BeginScopedEffects(ctx, chatIntent("", cfg.Name)); err != nil {
		return boxRoleReceipt{}, err
	}
	room, err := store.SetChannelRole(target.RoomID, status.Room.Generation, target.ChannelID, target.MemberID, target.BoxID, role)
	if err != nil {
		return boxRoleReceipt{}, err
	}
	receipt := boxRoleReceipt{roleTarget: target, Generation: room.Generation, Delivery: "applied"}
	if role != nil {
		receipt.Source, receipt.Digest = role.Source, role.Digest
	}
	if err := store.PublishChannelRoles(room.ID, status.Server.AppliedGeneration); err != nil {
		publicationFailed = true
		receipt.Delivery = "pending"
		return receipt, fmt.Errorf("channel role saved; delivery pending, run chat ensure: %w", err)
	}
	return receipt, nil
}

func hasAppliedRoleACL(status managedchat.Status) bool {
	return status.Room != nil && !status.Room.ChannelLifecyclePending && status.ServerReady &&
		status.Server != nil && status.Server.AppliedGeneration == status.Room.Generation
}

func refreshAppliedChannelRoles(store managedchat.Store, status managedchat.Status) error {
	if !hasAppliedRoleACL(status) {
		return nil
	}
	return store.PublishChannelRoles(status.Room.ID, status.Server.AppliedGeneration)
}

func newBoxRoleImportCmd() *cobra.Command {
	return &cobra.Command{
		Use: "import NAME FILE", Short: "Copy a selected Markdown file into the host role catalog",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			root, err := hostDefinitionRoot()
			if err != nil {
				return err
			}
			file, err := filepath.Abs(args[1])
			if err != nil {
				return err
			}
			raw, err := safepath.ReadFile(filepath.Dir(file), filepath.Base(file), managedchat.MaxDocument)
			if err != nil {
				return err
			}
			key := boxtemplate.Key{Kind: boxtemplate.RoleKind, Name: args[0]}
			held, err := hostcatalog.Acquire(cmd.Context(), root)
			if err != nil {
				return err
			}
			defer func() { _ = held.Close() }()
			item, err := boxtemplate.AddItem(held, key, []boxtemplate.File{{Name: boxrole.FileName, Data: raw}})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "user/"+item.Key.Name)
			return err
		},
	}
}
