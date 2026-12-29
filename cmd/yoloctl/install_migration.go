package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	vmhost "github.com/leogr/yoloctl/internal/vm"
)

var spaceImages = vmhost.HostImageSources()

// spaceAdvice is what one space needs after an install, for display only:
// install never runs a space command (option C). Problem is a failed check;
// Notice is existing guidance (a pending VM image update); Items are the
// commands the user may run, with what each does.
type spaceAdvice struct {
	Name, State, Header string
	Problem, Notice     string
	Items               []adviceItem
}

type adviceItem struct {
	Label string // update, recreate or optional
	Args  []string
	Note  string
}

// newVMEffects is what every place says that replaces a space's VM.
const newVMEffects = "Accounts, conversations, box settings and host workdirs stay. Running sessions stop. Ephemeral workdirs, container images, each box’s .cache, files in memory (tmpfs) and files stored only in containers are lost."

const recreateEffects = "a fresh VM. " + newVMEffects + " Start boxes afterwards."

// recreateSpaceQuestion asks before a space's VM is replaced.
func recreateSpaceQuestion(space string) string {
	return fmt.Sprintf("recreate space %s? %s [y/N]: ", space, newVMEffects)
}

// installSpaceAdvice inventories every space read-only. It never boots,
// locks or changes a space, and it never claims an image is current or
// obsolete: an absent default only says install did not change the image.
func installSpaceAdvice(ctx context.Context, target string) []spaceAdvice {
	root, err := layout.SpacesDir()
	if err != nil {
		return []spaceAdvice{{Problem: "could not list spaces: " + err.Error()}}
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return []spaceAdvice{{Problem: "could not list spaces: " + err.Error()}}
	}
	var advice []spaceAdvice
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		a := spaceAdvice{Name: name}
		if err := layout.ValidateExistingSpaceName(name); err != nil || !entry.IsDir() {
			a.Problem = "not a readable space directory"
			advice = append(advice, a)
			continue
		}
		boot, err := spaceconfig.LoadBootstrap(name)
		if err != nil {
			a.Problem = "could not read this space: " + err.Error()
			advice = append(advice, a)
			continue
		}
		if boot.ImageUpdate != nil {
			a.Notice = vmhost.PendingImageUpdate(boot).Error()
			advice = append(advice, a)
			continue
		}
		observeCtx, cancel := context.WithTimeout(ctx, time.Minute)
		snapshot, err := observeInstallConsent(observeCtx, name)
		cancel()
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			a.Problem = "could not check this space: " + err.Error()
			advice = append(advice, a)
			continue
		}
		coherent, err := consentSnapshot(boot, snapshot.State)
		if err != nil || coherent != snapshot {
			a.Problem = "could not check this space: its settings changed during the check"
			advice = append(advice, a)
			continue
		}
		a.State = strings.ToLower(snapshot.State)
		if recreate, problem := spaceImages.InstallPrerequisite(boot); problem != "" {
			a.Problem = problem
			advice = append(advice, a)
			continue
		} else if recreate {
			a.Header = "needs recreate"
			a.Items = []adviceItem{{Label: "recreate", Args: vmhost.RecreateArgs(name, boot.VM.Backend),
				Note: "this VM predates this build's OpenShell provisioning, so a controller update would fail; recreating deploys this build's controller and starts the VM: " + recreateEffects}}
			advice = append(advice, a)
			continue
		}
		if snapshot.Bundle != target {
			a.Header = "uses another controller build"
			note := "restarts eligible stale sessions and asks before replacing any container"
			if snapshot.State == "Stopped" {
				note = "starts the VM and asks before replacing any container"
			}
			a.Items = append(a.Items, adviceItem{Label: "update", Args: []string{"space", "upgrade", name}, Note: note})
		}
		if item, problem := installImageAdvice(boot); problem != "" {
			a.Problem = problem
		} else if item != nil {
			a.Items = append(a.Items, *item)
		}
		if a.Problem != "" || len(a.Items) > 0 {
			advice = append(advice, a)
		}
	}
	return advice
}

// printSpaceAdvice writes one block per space that needs something. When
// nothing was installed, the commands still select the old build.
func printSpaceAdvice(o installOut, advice []spaceAdvice, link string, installed bool) {
	notedOld := false
	for _, a := range advice {
		name := o.paint(roleBrand, a.Name)
		switch {
		case a.Name == "":
			o.bad(a.Problem)
			continue
		case a.Notice != "":
			o.warn(a.Notice)
			continue
		}
		if a.Problem != "" {
			o.bad(name, ": ", a.Problem)
		}
		if len(a.Items) == 0 {
			continue
		}
		if !installed && !notedOld {
			notedOld = true
			o.warn("Not installed yet: the commands below run ", o.paint(roleLabel, link), ", which still selects the old build until this release is installed.")
		}
		o.line()
		header := name
		if a.State != "" {
			state := o.paint(roleDim, " · "+a.State)
			if a.State == "running" {
				state = o.paint(roleDim, " · ") + o.paint(roleOK, "running")
			}
			header += state
		}
		if a.Header != "" {
			header += o.paint(roleDim, " · "+a.Header)
		}
		o.line(header)
		for _, item := range a.Items {
			role := roleWarn
			if item.Label == "optional" {
				role = roleDim
			}
			o.line("  ", o.paint(role, fmt.Sprintf("%-10s", item.Label)), o.paint(roleBold, installCommand(link, item.Args...)))
			o.dim(12, item.Note)
		}
	}
}

func installImageAdvice(boot *spaceconfig.Bootstrap) (*adviceItem, string) {
	note, problem := spaceImages.InstallDifference(boot)
	if note == "" {
		return nil, problem
	}
	return &adviceItem{Label: "optional", Args: vmhost.RecreateArgs(boot.Name, boot.VM.Backend), Note: note + ": " + recreateEffects}, ""
}

func confirmInstall(ctx context.Context, prompt string, in io.Reader, out io.Writer) (bool, error) {
	resumeSteps := suspendCLISteps()
	defer resumeSteps()
	_, _ = fmt.Fprint(out, prompt)
	answer, err := readAnswer(ctx, in)
	if errors.Is(err, io.EOF) {
		return false, nil
	}
	return answer == "y" || answer == "yes", err
}
