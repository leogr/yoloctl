package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/leogr/yoloctl/internal/logging"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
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
	reason, note, current := spaceImages.UpgradeDifference(boot)
	if reason == "" {
		return nil, note, current
	}
	return spaceVMReplacementFor(boot, reason), note, current
}

// spaceVMReplacementFor is the VM recreation that gives the space this
// build's VM: a Firecracker space also selects this build's image.
func spaceVMReplacementFor(boot *spaceconfig.Bootstrap, reason string) *spaceVMReplacement {
	return &spaceVMReplacement{reason: reason, args: vmhost.RecreateArgs(boot.Name, boot.VM.Backend)}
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
		return false, result, vmhost.PendingImageUpdate(boot)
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
		[]string{need.command(), "Recreation gives the space " + recreateEffects, chatUploadsVMSentence(space)})
	line := fmt.Sprintf("space %s VM (%%s): %s", space, need.command())
	if !spaceUpgradeVMInteractive(cmd) {
		result.noTerminal = true
		result.outstanding = append(result.outstanding, fmt.Sprintf(line, "needs terminal consent"))
		return false, result, nil
	}
	consent, err := confirmSpaceUpgradeVM(cmd.Context(), cmd.InOrStdin(), cmd.ErrOrStderr(), space)
	if err := cmd.Context().Err(); err != nil {
		return false, result, err // the chat check may have started the space
	}
	if err != nil {
		return false, result, fmt.Errorf("no change was made: %w", err)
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
func confirmSpaceUpgradeVM(ctx context.Context, in io.Reader, out io.Writer, space string) (spaceUpgradeConsent, error) {
	return readSpaceUpgradeConsent(ctx, in, out, fmt.Sprintf("Recreate VM %s now to match this build? The box review continues afterwards. [y/N]: ", space))
}

func readSpaceUpgradeConsent(ctx context.Context, in io.Reader, out io.Writer, prompt string) (spaceUpgradeConsent, error) {
	resume := suspendCLISteps()
	defer resume()
	if _, err := io.WriteString(out, prompt); err != nil {
		return upgradeUnanswered, err
	}
	answer, err := readAnswer(ctx, in)
	if errors.Is(err, io.EOF) {
		return upgradeUnanswered, nil
	}
	if err != nil {
		return upgradeUnanswered, err
	}
	switch answer {
	case "y", "yes":
		return upgradeAccepted, nil
	case "", "n", "no":
		return upgradeDeclined, nil
	}
	return upgradeUnanswered, nil
}
