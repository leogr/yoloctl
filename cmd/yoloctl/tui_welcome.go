package main

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/leogr/yoloctl/internal/agentbox"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/buildinfo"
	"github.com/leogr/yoloctl/internal/controller"
	"github.com/leogr/yoloctl/internal/legacychat"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/session"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/tui"
	vmhost "github.com/leogr/yoloctl/internal/vm"
	"github.com/leogr/yoloctl/internal/vmapi"
	"github.com/spf13/cobra"
)

// readWelcomeStatus runs off the UI loop. Advance only on settled observations,
// and stop as soon as a missing step is known.
func readWelcomeStatus(ctx context.Context, space string) tui.WelcomeStatus {
	ctx, cancel := context.WithTimeout(ctx, 2*vmapi.GuestProbeTimeout)
	defer cancel()
	boot, err := spaceconfig.LoadBootstrap(space)
	if errors.Is(err, os.ErrNotExist) {
		if names, err := spaceconfig.ListStrict(); err == nil && len(names) == 0 {
			return tui.WelcomeStatus{Step: tui.WelcomeNoSpace}
		} else if err == nil && !slices.Contains(names, space) {
			return tui.WelcomeStatus{Step: tui.WelcomeMissingSpace}
		}
	}
	if err != nil {
		return tui.WelcomeStatus{}
	}
	inst, found, err := findSpaceInstance(ctx, space)
	if err != nil {
		return tui.WelcomeStatus{}
	}
	if !found || inst.Status == "Stopped" {
		return tui.WelcomeStatus{Step: tui.WelcomeStopped}
	}
	if inst.Status != "Running" || boot.ImageUpdate != nil || boot.Bundle == "" {
		return tui.WelcomeStatus{}
	}
	identity, err := controller.ExecutableIdentity()
	if err != nil {
		return tui.WelcomeStatus{}
	}
	if boot.Bundle != identity {
		if olderWelcomeRelease(ctx, boot) {
			return tui.WelcomeStatus{Step: tui.WelcomeUpgrade}
		}
		return tui.WelcomeStatus{}
	}

	var boxes []controllerBoxView
	if err := controllerJSON(ctx, boot, "box.inventory", nil, nil, &boxes, io.Discard); err != nil {
		return tui.WelcomeStatus{}
	}
	return welcomeBoxStatus(boxes, func() (managedchat.Status, error) {
		var status managedchat.Status
		err := controllerJSON(ctx, boot, "chat.status", nil, nil, &status, io.Discard)
		return status, err
	})
}

// tuiCreatedSpace names the space a palette argv creates: SPACE of
// `space create SPACE`, found and parsed with the CLI's own space command,
// aliases and root log flags. Help, a line the flags refuse and a create
// without SPACE (it creates the TUI's own space) name none.
func tuiCreatedSpace(args []string) string {
	cmd, rest := findSpaceCommand(args, "create")
	if cmd == nil {
		return ""
	}
	cmd.InitDefaultHelpFlag()
	if err := cmd.ParseFlags(rest); err != nil {
		return ""
	}
	if help, err := cmd.Flags().GetBool("help"); err != nil || help {
		return ""
	}
	if positional := cmd.Flags().Args(); len(positional) == 1 {
		return positional[0]
	}
	return ""
}

// findSpaceCommand returns `space NAME` and its arguments when args call it,
// through aliases and root log flags too, and nil otherwise. Only a line with
// the word NAME builds this small tree; the space commands register no flag
// completions, so nothing stays in Cobra's process-wide table.
func findSpaceCommand(args []string, name string) (*cobra.Command, []string) {
	if !slices.Contains(args, name) {
		return nil, nil
	}
	root := &cobra.Command{Use: "yoloctl"}
	addLogFlags(root)
	space := newSpaceCmd()
	space.AddCommand(newSpaceImportCmd())
	root.AddCommand(space)
	cmd, rest, err := root.Find(args)
	if err != nil || cmd != findByPath(root, "space", name) {
		return nil, nil
	}
	return cmd, rest
}

// A bundle mismatch alone has no ordering (for example two dev builds or a
// host downgrade). Confirm the selected guest's release before suggesting an upgrade.
func olderWelcomeRelease(ctx context.Context, boot *spaceconfig.Bootstrap) bool {
	if !buildinfo.IsRelease(version) {
		return false
	}
	var info versionInfo
	command := vmhost.ShellCommand(ctx, boot.Name, session.VMBinaryPath, "version", "--json")
	raw := boundedBuffer{Limit: 64 << 10}
	command.Stdout = &raw
	if err := command.Run(); err != nil {
		return false
	}
	if err := decodeBoundedJSON(&raw.Buffer, &info, raw.Limit); err != nil {
		return false
	}
	return info.Bundle == boot.Bundle && buildinfo.IsRelease(info.Yoloctl) && buildinfo.CompareRelease(info.Yoloctl, version) < 0
}

func welcomeBoxStatus(boxes []controllerBoxView, readChat func() (managedchat.Status, error)) tui.WelcomeStatus {
	var operators []controllerBoxView
	var declarations int
	for _, box := range boxes {
		if box.State.Declaration == boxstate.DeclarationMissing {
			continue
		}
		if box.State.Declaration != boxstate.DeclarationDeclared || box.Config == nil {
			return tui.WelcomeStatus{}
		}
		declarations++
		enabled, err := agentbox.OperatorEnabled(box.Config)
		if err != nil {
			return tui.WelcomeStatus{}
		}
		if enabled {
			operators = append(operators, box)
		}
	}
	if len(operators) == 0 {
		return tui.WelcomeStatus{Step: tui.WelcomeNoOperator}
	}

	chat, err := readChat()
	if err != nil {
		return tui.WelcomeStatus{}
	}
	if chat.Room == nil || chat.SetupRequired {
		return tui.WelcomeStatus{Step: tui.WelcomeNoChat}
	}
	// A room that still has to move shows only its one remedy.
	if err := legacychat.FromStatus(chat); err != nil {
		return tui.WelcomeStatus{Step: tui.WelcomeChatMove, ChatMoveRemedy: err.Error()}
	}
	if !chat.ServerReady || !chat.Room.Backend.IsService() {
		return tui.WelcomeStatus{}
	}
	for _, entry := range operators {
		op := entry.Config
		for _, member := range chat.Room.Members {
			if op.ID != "" && !member.Revoked && member.Name == op.Name && member.BoxID == op.ID {
				if declarations == 1 {
					return tui.WelcomeStatus{Step: tui.WelcomeOnlyOperator, Operator: op.Name}
				}
				return tui.WelcomeStatus{Step: tui.WelcomeReady}
			}
		}
	}
	index := slices.IndexFunc(operators, func(view controllerBoxView) bool {
		return view.ChatDeclared != nil && *view.ChatDeclared
	})
	if index < 0 {
		target := operators[0]
		if target.ChatDeclared == nil {
			return tui.WelcomeStatus{}
		}
		return tui.WelcomeStatus{Step: tui.WelcomeEnroll, Operator: target.Config.Name,
			ChatFeatureRemedy: missingChatFeature(target.Config.Space, target.Config.Name).Error()}
	}
	target := operators[index]
	step := tui.WelcomeStatus{Step: tui.WelcomeEnroll, Operator: target.Config.Name}
	switch target.State.Runtime {
	case boxstate.RuntimeMissing:
	case boxstate.RuntimeRunning, boxstate.RuntimeStopped:
		if target.Container == nil {
			return tui.WelcomeStatus{}
		}
		step.EnrollUpgrade = !slices.Contains(strings.Split(target.Container.Labels, ","), managedchat.LayoutLabel+"="+managedchat.FixedLayout)
		step.EnrollRunning = target.State.Runtime == boxstate.RuntimeRunning && !step.EnrollUpgrade
	default:
		return tui.WelcomeStatus{}
	}
	return step
}
