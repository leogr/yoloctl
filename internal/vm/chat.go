package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/lima"
	"github.com/leogr/yoloctl/internal/spaceconfig"
	"github.com/leogr/yoloctl/internal/vmwire"
)

// ProvisionChat completes a pending guest profile. Only that path checkpoints
// the selected controller before fetching the pinned programs.
func ProvisionChat(ctx context.Context, boot *spaceconfig.Bootstrap, pending func() error, errw io.Writer) error {
	if boot.VM.Backend != "lima" && boot.VM.Backend != "" {
		return nil
	}
	if err := lima.ProvisionChat(ctx, boot.Name, pending, errw); err != nil {
		return fmt.Errorf("provision Lima chat profile: %w. If provisioning keeps failing, %s", err, limaChatReplacementRemedy(boot.Name))
	}
	return nil
}

// ChatReplacement keeps media and old-guest checks together. The host owns
// consent, the approved data snapshot and controller recovery.
type ChatReplacement struct {
	PrepareMedia func(context.Context) error
	Verify       func(context.Context, *spaceconfig.Bootstrap, io.Writer) error
	Drain        func(context.Context, *spaceconfig.Bootstrap, io.Writer) error
	Control      func(context.Context, *spaceconfig.Bootstrap, string, io.Writer) error
	Failure      func(error) (error, bool)
	Upgrade      bool
}

// BeforeRemoval returns a recovery action for a failed replacement. Only
// a VM with separately provisioned chat needs this handoff.
func (r ChatReplacement) BeforeRemoval(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer) (func(), error) {
	if boot.VM.Backend != "lima" && boot.VM.Backend != "" {
		return nil, nil
	}
	if r.PrepareMedia == nil {
		r.PrepareMedia = lima.PrepareChatMedia
	}
	if err := r.PrepareMedia(ctx); err != nil {
		return nil, fmt.Errorf("could not prepare Lima chat media. Old VM retained: %w", err)
	}
	if err := r.Verify(ctx, boot, notice); err != nil {
		return nil, err
	}
	resume, err := r.quiesce(ctx, boot, notice)
	if err != nil {
		err, halt := r.Failure(err)
		if halt {
			return nil, fmt.Errorf("could not retire Lima chat before replacement. Old VM retained: %w", err)
		}
		return nil, ChatRetirementError(boot.Name, err, r.Upgrade)
	}
	return resume, nil
}

// A fresh current or older Lima chat profile can have a service writer. Use
// the controller selected by the old guest, with admission drained. An older
// VM without the profile cannot have this service, so it needs no new RPC.
// For states other than Running, the existing teardown checks VM shutdown.
func (r ChatReplacement) quiesce(ctx context.Context, boot *spaceconfig.Bootstrap, notice io.Writer) (func(), error) {
	nothing := func() {}
	inst, found, err := New().Lookup(ctx, boot.Name)
	if err != nil || !found || inst.Status != "Running" {
		return nothing, err
	}
	check := ShellCommand(ctx, boot.Name, "sudo", "sh", "-c", `if [ -e "$1" ] || [ -L "$1" ]; then echo present; else echo absent; fi`, "chat-profile", vmwire.LimaChatProvision)
	flush := Notices(notice).AttachTool(ctx, check)
	raw, err := check.Output()
	flush()
	if err != nil {
		return nothing, err
	}
	switch strings.TrimSpace(string(raw)) {
	case "absent":
		return nothing, nil
	case "present":
	default:
		return nothing, errors.New("cannot establish the old VM's chat profile")
	}
	resume := func() {
		recoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		inst, found, err := New().Lookup(recoverCtx, boot.Name)
		if err != nil || !found || inst.Status != "Running" {
			return
		}
		_ = r.Control(recoverCtx, boot, "control.resume", notice)
	}
	if err := r.Drain(ctx, boot, notice); err != nil {
		resume()
		return nothing, err
	}
	cmd := ShellCommand(ctx, boot.Name, "sudo", vmwire.GuestBinary, vmwire.LimaChatCommand, "quiesce-room")
	if err := Notices(notice).RunTool(ctx, cmd); err != nil {
		resume()
		return nothing, err
	}
	return resume, nil
}

func limaChatReplacementRemedy(space string) string {
	return fmt.Sprintf("run `yoloctl space stop %[1]s`, then `yoloctl space recreate %[1]s`", space)
}

func ChatRetirementError(space string, cause error, upgrade bool) error {
	remedy := limaChatReplacementRemedy(space)
	if upgrade {
		remedy += fmt.Sprintf(". To finish the upgrade, then run `yoloctl space upgrade %s`.", space)
	}
	return fmt.Errorf("could not retire Lima chat before replacement. Old VM retained: %w. To replace it, %s", cause, remedy)
}
