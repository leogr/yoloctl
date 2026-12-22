package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/leogr/yoloctl/internal/agentprofile"
	"github.com/leogr/yoloctl/internal/boxstate"
	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
	"github.com/leogr/yoloctl/internal/releasebundle"
	"github.com/leogr/yoloctl/internal/spaceconfig"
)

// upgradeMemberBlock is an active chat member that stops the upgrade and that
// one command of the space's own build corrects. The VM reports it and the
// host says it, because only the host knows where that build is installed.
type upgradeMemberBlock struct {
	Box string
	// Gone is a member without any box of its name, and ID its member ID.
	// Otherwise its box uses the removed Gemini agent.
	Gone bool
	ID   string
}

func findUpgradeMemberBlock(boxes []boxstate.Box, room *managedchat.Room) *upgradeMemberBlock {
	byName := make(map[string]boxstate.Box, len(boxes))
	for _, box := range boxes {
		byName[box.Name] = box
	}
	for _, member := range room.Members {
		if member.Revoked {
			continue
		}
		box, found := byName[member.Name]
		if !found {
			return &upgradeMemberBlock{Box: member.Name, Gone: true, ID: member.ID}
		}
		if box.Config != nil && box.Config.ID == member.BoxID && usesRemovedGemini(box.Config.Agent) {
			return &upgradeMemberBlock{Box: member.Name}
		}
	}
	return nil
}

// usesRemovedGemini is false for a custom agent of that name.
func usesRemovedGemini(agent string) bool {
	_, err := agentprofile.LookupForBox(agent)
	return errors.Is(err, agentprofile.ErrGeminiRemoved)
}

// selectedProgram names the yoloctl that the space still runs: the installed
// copy, which the installer keeps, or its release. It names none when the
// space already runs this build, or an own build that is not installed.
func (r *retainedChatReader) selectedProgram(boot *spaceconfig.Bootstrap, invoking string) (where, program string, named bool) {
	if boot.Bundle == invoking {
		return "", "", false
	}
	if root, err := layout.InstallRoot(); err == nil {
		build := releasebundle.Manifest{Version: r.upgradeVersion, OS: runtime.GOOS, Arch: runtime.GOARCH, Bundle: boot.Bundle}
		path := filepath.Join(root, "bundles", build.Key(), "yoloctl")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return "the yoloctl that this space still runs:", path, true
		}
	}
	if !r.upgradeRelease {
		return "", "", false
	}
	return fmt.Sprintf("yoloctl %[1]s. Download it from https://github.com/leogr/yoloctl/releases/tag/%[1]s, unpack it, and run this in the unpacked folder, without installing it:", r.upgradeVersion), "./yoloctl", true
}

// memberBlockError says what blocks the upgrade and gives the one command.
func (r *retainedChatReader) memberBlockError(space, where, program string, block *upgradeMemberBlock) error {
	what, how, args, then := "uses Gemini, which this build no longer has", "Choose another agent", []string{"box", "edit"},
		"In the editor, change agent, for example to pi. If they are there, remove gemini under features and the mount at /home/sandbox/.gemini. Then"
	target := block.Box
	if block.Gone {
		if layout.ValidateIdentity(target) == nil {
			target = block.ID // chat revoke reads such a name as a member ID
		}
		what, how, args, then = "no longer exists, but it's still a member of the chat", "Remove the member", []string{"chat", "revoke"}, "Then"
	}
	started := ""
	if r.started {
		started = " The space was started to check its chat room and is running."
	}
	command := installCommand(program, append(args, target, "--space", space)...)
	return asUserError(fmt.Errorf("Box %s %s, so space %s can't be upgraded yet. Nothing in the space was changed.%s %s with %s\n  %s\n%s run yoloctl space upgrade %s again.", //nolint:staticcheck // shown to the person as written
		block.Box, what, space, started, how, where, command, then, space))
}

// maintenanceAdvice is the way on for a controller that an earlier command
// closed and that nothing reopened: it refuses each further upgrade.
func maintenanceAdvice(space string) string {
	return strings.ReplaceAll("Space NAME is still closed by an earlier command that didn't finish. Wait until running work is done, such as an image build. Then run yoloctl space stop NAME && yoloctl space upgrade NAME. Stopping the space ends everything that still runs in it.", "NAME", space)
}
