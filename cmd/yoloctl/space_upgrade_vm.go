package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/pkg/prettylog"
	"github.com/spf13/cobra"
)

// spaceVMReplacement is a VM recreation that this build can prove the space
// needs to match it, with the recreate command that brings it there.
type spaceVMReplacement struct {
	reason string
	args   []string // yoloctl arguments
}

func (r spaceVMReplacement) command() string { return "yoloctl " + strings.Join(r.args, " ") }

// spaceUpgradeVMResult is what an unapplied VM replacement leaves for the
// rest of the upgrade to report: an explicit decline, or a question that had no
// answer.
type spaceUpgradeVMResult struct {
	declined, outstanding []string
	comparisonNote        string
	// asked is a VM question shown or due; noTerminal is one that could not
	// be shown. chatServerCurrent is a comparison that found this build's
	// VM chat server (fact 3 of the cutover: the VM carries it).
	asked, noTerminal, chatServerCurrent bool
}

// readSpaceVMReplacement compares the space's VM with this build using only the
// existing read-only selections that install advice also uses: a Firecracker
// space's recorded image against this build's published default image, and a
// Lima space's effective container-stack archives against this build's
// template pins. It never boots, prepares, downloads or changes anything. note
// names what could not be compared; on Lima, template differences beyond the
// OpenShell provisioning (checked separately as VM compatibility) and the
// container-stack pins are not detectable.
func readSpaceVMReplacement(boot *spaceconfig.Bootstrap) (*spaceVMReplacement, string) {
	need, note, _ := compareSpaceVM(boot)
	return need, note
}

// compareSpaceVM is readSpaceVMReplacement that also reports whether the
// comparison found this build's VM chat server: a current Firecracker image,
// or a Lima VM whose stack and chat profile match this build.
func compareSpaceVM(boot *spaceconfig.Bootstrap) (*spaceVMReplacement, string, bool) {
	if boot.VM.Backend == "firecracker" {
		state, err := firecrackerImageState(boot)
		switch {
		case err != nil:
			return nil, "could not compare this space's VM image with this build's: " + err.Error(), false
		case state == vmImageCurrent:
			return nil, "", true
		}
		reason := "this space's VM image is not this build's default VM image"
		if state == vmImageNotPrepared {
			reason = "this build's default VM image has not been prepared on this host, so this space does not use it"
		}
		return spaceVMReplacementFor(boot, reason), "", false
	}
	const undetectable = "Lima VM template changes other than its OpenShell provisioning, container-stack pins and chat profile are not detectable"
	state, problem := readLimaStackState(boot.Name)
	switch {
	case problem != "":
		return nil, problem + "; " + strings.ToLower(undetectable[:1]) + undetectable[1:], false
	case state == limaStackDiffers:
		return spaceVMReplacementFor(boot, "this space's Lima container stack is pinned to other versions than this build's"), "", false
	case state == limaStackUnpinnedSpace:
		return spaceVMReplacementFor(boot, "this space's Lima container stack is unpinned and follows the host's Lima default, while this build pins it"), "", false
	}
	if err := lima.CheckChatVMProfile(boot.Name); errors.Is(err, lima.ErrChatVMProfileDiffers) {
		return spaceVMReplacementFor(boot, err.Error()), "", false
	} else if err != nil {
		return nil, "could not compare Lima chat provisioning: " + err.Error() + "; " + undetectable, false
	}
	return nil, undetectable, true
}

// spaceVMReplacementFor is the VM recreation that gives the space this
// build's VM: a Firecracker space also selects this build's image.
func spaceVMReplacementFor(boot *spaceconfig.Bootstrap, reason string) *spaceVMReplacement {
	args := []string{"space", "recreate", boot.Name}
	if boot.VM.Backend == "firecracker" {
		args = append(args, "--update-vm-image")
	}
	return &spaceVMReplacement{reason: reason, args: args}
}

// spaceUpgradeVMInteractive reports whether a person can answer at the
// terminal: the answer is read from stdin and the question shown on stderr.
var spaceUpgradeVMInteractive = func(cmd *cobra.Command) bool {
	return stdinIsTerminalFn(cmd.InOrStdin()) && writerIsTerminal(cmd.ErrOrStderr())
}

// offerSpaceUpgradeVMRecreate runs before the controller update. When this build
// can prove the space's VM does not match it, it shows why and asks once,
// default No. A yes runs the ordinary `space recreate --force` with this
// build's image selection (the same command as the VM compatibility repair),
// which also deploys this build's controller, so the caller continues with the
// repaired-upgrade box review. A no is a warning; no terminal or no answer
// leaves the recreate outstanding. Recreation is never automatic.
func offerSpaceUpgradeVMRecreate(cmd *cobra.Command, space string) (bool, spaceUpgradeVMResult, error) {
	var result spaceUpgradeVMResult
	boot, err := loadRequiredSpaceBootstrap(space)
	if err != nil {
		return false, result, err
	}
	if boot.ImageUpdate != nil {
		return false, result, pendingImageUpdate(boot)
	}
	need, note, current := compareSpaceVM(boot)
	result.chatServerCurrent = current
	result.comparisonNote = note
	if note != "" {
		cliNotice(logging.Host, "Space %s: %s.", space, note)
	}
	if need == nil {
		return false, result, nil
	}
	return askSpaceUpgradeVM(cmd, boot, need, result)
}

// askSpaceUpgradeVM shows why the VM needs a recreate and asks once,
// default No; a yes recreates it with the chat data consent.
func askSpaceUpgradeVM(cmd *cobra.Command, boot *spaceconfig.Bootstrap, need *spaceVMReplacement, result spaceUpgradeVMResult) (bool, spaceUpgradeVMResult, error) {
	space := boot.Name
	if err := cmd.Context().Err(); err != nil {
		return false, result, err
	}
	result.asked = true
	cliLogLines(prettylog.LevelNotice, logging.Host, fmt.Sprintf("Space %s needs a VM recreate to match this build: %s.", space, need.reason),
		[]string{need.command(), "Recreation gives the space a fresh VM: " + recreateEffects + ".", chatUploadsVMSentence(space)})
	line := fmt.Sprintf("space %s VM (%%s): %s", space, need.command())
	if !spaceUpgradeVMInteractive(cmd) {
		result.noTerminal = true
		result.outstanding = append(result.outstanding, fmt.Sprintf(line, "needs terminal consent"))
		return false, result, nil
	}
	consent, err := confirmSpaceUpgradeVM(cmd.InOrStdin(), cmd.ErrOrStderr(), space)
	if err != nil {
		return false, result, fmt.Errorf("no change was made: %w", err)
	}
	if err := cmd.Context().Err(); err != nil {
		return false, result, err
	}
	switch consent {
	case upgradeAccepted:
		if err := recreateWithChatDataUpgrade(cmd, boot, false); err != nil {
			if errors.Is(err, errChatDataUpgradeDeclined) {
				result.declined = append(result.declined, fmt.Sprintf(line, "chat data migration declined"))
				return false, result, err
			}
			return false, result, err
		}
		return true, result, nil
	case upgradeDeclined:
		result.declined = append(result.declined, fmt.Sprintf(line, "declined"))
	default:
		result.outstanding = append(result.outstanding, fmt.Sprintf(line, "no yes or no answer received"))
	}
	return false, result, nil
}

// confirmSpaceUpgradeVM reads exactly one answer line byte by byte, so it never
// consumes input meant for the box questions that follow. Blank, n and no
// decline; y and yes accept; EOF or anything else leaves it unanswered.
func confirmSpaceUpgradeVM(in io.Reader, out io.Writer, space string) (spaceUpgradeConsent, error) {
	return readSpaceUpgradeConsent(in, out, fmt.Sprintf("Recreate VM %s now to match this build? The box review continues afterwards. [y/N]: ", space))
}

func readSpaceUpgradeConsent(in io.Reader, out io.Writer, prompt string) (spaceUpgradeConsent, error) {
	resume := suspendCLISteps()
	defer resume()
	if _, err := io.WriteString(out, prompt); err != nil {
		return upgradeUnanswered, err
	}
	var answer strings.Builder
	one := []byte{0}
	for {
		n, err := in.Read(one)
		if n > 0 {
			if one[0] == '\n' {
				break
			}
			if answer.Len() < 128 {
				answer.WriteByte(one[0])
			}
		}
		if errors.Is(err, io.EOF) {
			return upgradeUnanswered, nil
		}
		if err != nil {
			return upgradeUnanswered, err
		}
	}
	switch strings.ToLower(strings.TrimSpace(answer.String())) {
	case "y", "yes":
		return upgradeAccepted, nil
	case "", "n", "no":
		return upgradeDeclined, nil
	}
	return upgradeUnanswered, nil
}
